package recordingplan

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/play"
	"uvplatform.com/uvp-gb28181/app/gb28181/stream"
)

type LiveEnsurer interface {
	EnsureLive(context.Context, play.Request) (*play.Result, error)
}

type RecordingLifecycle interface {
	Enable(context.Context, uint) (*models.GbChannel, error)
	BeginPlanRecording(context.Context, uint, string) error
	Disable(context.Context, uint) (*models.GbChannel, error)
}

type ConditionalGenerationStopper interface {
	StopOnNoneReader(context.Context, stream.LiveRef) (bool, error)
}

type SourceLeaseChecker interface {
	HasLease(string) bool
}

type ChannelTarget struct {
	ID          uint
	DeviceCode  string
	ChannelCode string
}

type OrchestrationError struct {
	Stage string
	Err   error
}

func (e *OrchestrationError) Error() string { return fmt.Sprintf("%s: %v", e.Stage, e.Err) }
func (e *OrchestrationError) Unwrap() error { return e.Err }

type activePlanRecording struct {
	result *play.Result
	lease  *play.SourceLease
}

type channelLock struct {
	mutex sync.Mutex
	refs  int
}

type Orchestrator struct {
	live       LiveEnsurer
	recording  RecordingLifecycle
	leases     *play.SourceLeaseRegistry
	stopper    ConditionalGenerationStopper
	allLeases  SourceLeaseChecker
	activeMu   sync.RWMutex
	active     map[uint]activePlanRecording
	channelMu  sync.Mutex
	channelMux map[uint]*channelLock
}

func NewOrchestrator(live LiveEnsurer, recording RecordingLifecycle, leases *play.SourceLeaseRegistry, stopper ConditionalGenerationStopper) *Orchestrator {
	if leases == nil {
		leases = play.NewSourceLeaseRegistry()
	}
	return &Orchestrator{live: live, recording: recording, leases: leases, stopper: stopper, active: make(map[uint]activePlanRecording), channelMux: make(map[uint]*channelLock)}
}

func (o *Orchestrator) SetCombinedLeaseChecker(checker SourceLeaseChecker) { o.allLeases = checker }

func (o *Orchestrator) Start(ctx context.Context, target ChannelTarget) (*play.Result, error) {
	unlock := o.lockChannel(target.ID)
	defer unlock()
	current, reused := o.current(target.ID)
	if reused && !o.isCurrent(current.result) {
		// 固定流可能已有新代次。只释放旧租约，不能按流名停止新会话。
		if err := o.forget(target.ID, current); err != nil {
			return nil, err
		}
		reused = false
	}
	if !reused {
		if _, err := o.recording.Enable(ctx, target.ID); err != nil {
			return nil, &OrchestrationError{Stage: FailureRecordStart, Err: err}
		}
		result, err := o.live.EnsureLive(ctx, play.Request{DeviceID: target.DeviceCode, ChannelID: target.ChannelCode, Trigger: "recording-plan"})
		if err != nil {
			stage := FailureStreamStart
			if errors.Is(err, play.ErrStreamNotReady) || errors.Is(err, play.ErrPlayTimeout) {
				stage = FailureMediaWait
			}
			return nil, &OrchestrationError{Stage: stage, Err: err}
		}
		if result == nil || result.StreamID == "" || result.Generation == 0 {
			return nil, &OrchestrationError{Stage: FailureMediaWait, Err: errors.New("媒体流缺少有效代际")}
		}
		current.result = result
		current.lease = o.leases.Acquire(result.StreamID, result.Generation, fmt.Sprintf("recording-plan:%d", target.ID))
	}
	// 同一代流也可能已经停录，必须确认录像机状态。
	if err := o.recording.BeginPlanRecording(ctx, target.ID, current.result.StreamID); err != nil {
		_ = o.forget(target.ID, current)
		return nil, &OrchestrationError{Stage: FailureRecordStart, Err: err}
	}
	if !o.isCurrent(current.result) {
		_ = o.forget(target.ID, current)
		return nil, &OrchestrationError{Stage: FailureMediaWait, Err: errors.New("起录期间媒体流已变更")}
	}
	o.activeMu.Lock()
	o.active[target.ID] = current
	o.activeMu.Unlock()
	result := *current.result
	result.Reused = reused || result.Reused
	return &result, nil
}

func (o *Orchestrator) Stop(ctx context.Context, channelID uint) error {
	unlock := o.lockChannel(channelID)
	defer unlock()
	channel, err := o.recording.Disable(ctx, channelID)
	if err != nil {
		return &OrchestrationError{Stage: FailureRecordStart, Err: err}
	}
	current, ok := o.current(channelID)
	if !ok && channel != nil && channel.StreamID != "" {
		// Live sessions can survive a restart while the plan's in-memory state does not.
		if provider, supports := o.stopper.(LiveCurrentProvider); supports {
			if ref, exists := provider.CurrentLiveRef(channel.StreamID); exists && ref.SSRC == channel.CurrentSSRC {
				result := &play.Result{StreamID: ref.StreamID, SSRC: ref.SSRC, Generation: ref.Generation}
				if ref.NodeID != 0 {
					result.Node = &play.ResultNode{ID: ref.NodeID}
				}
				current = activePlanRecording{result: result, lease: o.leases.Acquire(ref.StreamID, ref.Generation, fmt.Sprintf("recording-plan:%d", channelID))}
				o.activeMu.Lock()
				o.active[channelID] = current
				o.activeMu.Unlock()
				ok = true
			}
		}
	}
	if !ok {
		return nil
	}
	if o.stopper != nil && (o.allLeases == nil || !o.allLeases.HasLease(current.result.StreamID)) {
		nodeID := int64(0)
		if current.result.Node != nil {
			nodeID = current.result.Node.ID
		}
		if _, err := o.stopper.StopOnNoneReader(ctx, stream.LiveRef{
			StreamID: current.result.StreamID, SSRC: current.result.SSRC,
			Generation: current.result.Generation, NodeID: nodeID,
		}); err != nil {
			return err
		}
	}
	return o.forget(channelID, current)
}

func (o *Orchestrator) isCurrent(result *play.Result) bool {
	provider, ok := o.stopper.(LiveCurrentProvider)
	if !ok {
		return true
	}
	ref, exists := provider.CurrentLiveRef(result.StreamID)
	return exists && ref.Generation == result.Generation && ref.SSRC == result.SSRC &&
		(result.Node == nil || ref.NodeID == result.Node.ID)
}

// 调用方已持有该通道的锁。
func (o *Orchestrator) forget(channelID uint, current activePlanRecording) error {
	if err := current.lease.Release(); err != nil {
		return err
	}
	o.activeMu.Lock()
	delete(o.active, channelID)
	o.activeMu.Unlock()
	return nil
}

func (o *Orchestrator) current(channelID uint) (activePlanRecording, bool) {
	o.activeMu.RLock()
	current, ok := o.active[channelID]
	o.activeMu.RUnlock()
	return current, ok
}

func (o *Orchestrator) lockChannel(channelID uint) func() {
	o.channelMu.Lock()
	lock := o.channelMux[channelID]
	if lock == nil {
		lock = &channelLock{}
		o.channelMux[channelID] = lock
	}
	lock.refs++
	o.channelMu.Unlock()
	lock.mutex.Lock()
	return func() {
		lock.mutex.Unlock()
		o.channelMu.Lock()
		lock.refs--
		if lock.refs == 0 && o.channelMux[channelID] == lock {
			delete(o.channelMux, channelID)
		}
		o.channelMu.Unlock()
	}
}
