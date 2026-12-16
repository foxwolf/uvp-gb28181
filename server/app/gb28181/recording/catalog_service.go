package recording

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
)

var (
	ErrCatalogAccessRevoked     = errors.New("cloud recording access revoked")
	ErrCatalogNodeMissing       = errors.New("cloud recording node missing")
	ErrCatalogNodeOffline       = errors.New("cloud recording node offline")
	ErrCatalogFileMissing       = errors.New("cloud recording file missing")
	ErrCatalogAccessUnavailable = errors.New("cloud recording access unavailable")
	ErrRecordingSessionNotFound = errors.New("active recording session not found")
)

type CatalogAccess struct {
	FullAccess bool
	DeptIDs    []uint
}

type CatalogAccessResolver func(context.Context, uint) (CatalogAccess, error)
type CatalogPermissionChecker func(context.Context, uint, string, string) (bool, error)
type CatalogDownloaderFactory func(*node.Node) ContentDownloader
type CatalogFileClient interface {
	DeleteMP4RecordFile(context.Context, string, string, string, string, string) error
}
type CatalogFileClientFactory func(*node.Node) CatalogFileClient
type CatalogRecordingStopper interface {
	StopSession(context.Context, uint, uint64) (*models.GbChannel, error)
}

type CatalogScheduler interface {
	Enqueue(string, []int64, *time.Time, *time.Time) ([]int64, error)
}

type CatalogQueryRepository interface {
	ListCatalogFiles(context.Context, FileQuery) (FilePage, error)
	ListCatalogFileDates(context.Context, FileQuery, time.Time, time.Time) ([]FileDateCount, error)
	CatalogOptions(context.Context, FileQuery) (CatalogOptions, error)
	GetCatalogFile(context.Context, uint64, []uint, bool) (*models.GbRecordingFile, error)
	DeleteCatalogFile(context.Context, uint64) error
	ListActiveCatalogSessions(context.Context, []uint, bool) ([]ActiveCatalogSession, error)
	ListCatalogReconcileStates(context.Context) ([]models.GbRecordingReconcileState, error)
	// 保留期清理：按 id 游标粗筛可能已到期的云端录像，以及计划里最短的保存天数。
	ListCatalogFilesForRetention(context.Context, time.Time, uint64, int) ([]models.GbRecordingFile, error)
	MinChannelRetentionDays(context.Context) (int, error)
}

type CatalogServiceConfig struct {
	Repo             CatalogQueryRepository
	Nodes            CatalogNodeLookup
	Scheduler        CatalogScheduler
	Signer           *CapabilitySigner
	ResolveAccess    CatalogAccessResolver
	CheckPermission  CatalogPermissionChecker
	NewDownloader    CatalogDownloaderFactory
	NewFileClient    CatalogFileClientFactory
	RecordingStopper CatalogRecordingStopper
	Proxy            *ContentProxy
	Downloads        *DownloadRegistry
	// RetentionDays 动态返回云端录像默认保留天数（与服务配置页同一个值）。
	// 台账的「剩余清理时间」靠它推算，改配置立即生效、不必重启。
	RetentionDays func() int
	// LookupChannelRetentionDays 按通道解析录像计划单独设置的保存天数。
	// 缺失的通道 / 返回 <=0 时回落 RetentionDays；查询失败也按全局默认展示，
	// 不能因为计划表查询异常把整页台账拖挂。
	LookupChannelRetentionDays func(ctx context.Context, channelIDs []uint) (map[uint]int, error)
}

type CatalogService struct {
	repo             CatalogQueryRepository
	nodes            CatalogNodeLookup
	scheduler        CatalogScheduler
	signer           *CapabilitySigner
	resolveAccess    CatalogAccessResolver
	checkPermission  CatalogPermissionChecker
	newDownloader    CatalogDownloaderFactory
	newFileClient    CatalogFileClientFactory
	recordingStopper CatalogRecordingStopper
	proxy            *ContentProxy
	downloads        *DownloadRegistry
	retentionDays    func() int
	lookupRetention  func(ctx context.Context, channelIDs []uint) (map[uint]int, error)
	// cleanupMu 保证同一时刻只有一轮保留期清理在跑（定时任务与手动触发撞车时后者直接跳过）。
	cleanupMu sync.Mutex
}

type FileDTOPage struct {
	List     []FileDTO `json:"list"`
	Total    int64     `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
}

type FileDatesDTO struct {
	Dates []string `json:"dates"`
}

func NewCatalogService(config CatalogServiceConfig) *CatalogService {
	proxy := config.Proxy
	if proxy == nil {
		proxy = NewContentProxy()
	}
	return &CatalogService{
		repo: config.Repo, nodes: config.Nodes, scheduler: config.Scheduler, signer: config.Signer,
		resolveAccess: config.ResolveAccess, checkPermission: config.CheckPermission,
		newDownloader: config.NewDownloader, proxy: proxy,
		newFileClient:    config.NewFileClient,
		recordingStopper: config.RecordingStopper,
		downloads:        config.Downloads,
		retentionDays:    config.RetentionDays,
		lookupRetention:  config.LookupChannelRetentionDays,
	}
}

// currentRetentionDays 返回当前生效的云端录像默认保留天数。
// 配置缺省/非法时用 DefaultRetentionDays，与配置页的出厂默认值同源。
func (s *CatalogService) currentRetentionDays() int {
	if s != nil && s.retentionDays != nil {
		if days := s.retentionDays(); days > 0 {
			return days
		}
	}
	return DefaultRetentionDays
}

// channelRetentionOverrides 批量解析通道级保存天数；计划未设置/查询失败返回空表，
// 由调用方回落全局默认值。
func (s *CatalogService) channelRetentionOverrides(ctx context.Context, channelIDs []uint) map[uint]int {
	if s == nil || s.lookupRetention == nil || len(channelIDs) == 0 {
		return nil
	}
	unique := make([]uint, 0, len(channelIDs))
	seen := make(map[uint]struct{}, len(channelIDs))
	for _, id := range channelIDs {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return nil
	}
	overrides, err := s.lookupRetention(ctx, unique)
	if err != nil {
		return nil
	}
	return overrides
}

// effectiveRetentionDays 按「录像计划优先、全局默认兜底」取一条录像的保存天数。
func effectiveRetentionDays(defaultDays int, overrides map[uint]int, channelID uint) int {
	if days := overrides[channelID]; days > 0 {
		return days
	}
	return defaultDays
}

type DeleteFileResult struct {
	ID        string `json:"id"`
	Deleted   bool   `json:"deleted"`
	ErrorCode string `json:"errorCode,omitempty"`
}

type DeleteBatchResult struct {
	DeletedCount int                `json:"deletedCount"`
	FailedCount  int                `json:"failedCount"`
	Results      []DeleteFileResult `json:"results"`
}

func (s *CatalogService) DeleteFile(ctx context.Context, userID uint, fileID uint64) (DeleteFileResult, error) {
	result := DeleteFileResult{ID: strconv.FormatUint(fileID, 10)}
	access, err := s.access(ctx, userID)
	if err != nil {
		return result, err
	}
	file, err := s.repo.GetCatalogFile(ctx, fileID, access.DeptIDs, access.FullAccess)
	if err != nil {
		return result, err
	}
	if err := s.deleteCatalogFileRecord(ctx, file); err != nil {
		return result, err
	}
	result.Deleted = true
	return result, nil
}

// deleteCatalogFileRecord 删除一条录像的物理文件与台账索引（手动删除与保留期
// 清理共用同一条路径：谁都不该绕过 ZLM 直接把物理文件留在节点盘上）。
//
//   - 已被对账标记缺失（MissingAt != nil）的文件不再请求节点，只清索引；
//   - ZLM 明确回报"文件已不在"时按幂等删除处理，索引一起清掉，否则这条记录
//     永远删不掉（重复点击只会继续报错）；
//   - 其它失败保留索引，物理文件还在就不该丢索引，留给下一轮重试。
func (s *CatalogService) deleteCatalogFileRecord(ctx context.Context, file *models.GbRecordingFile) error {
	if file.MissingAt == nil {
		if s.newFileClient == nil {
			return ErrCatalogAccessUnavailable
		}
		n, ok := s.nodes.Get(file.NodeID)
		if !ok {
			return ErrCatalogNodeMissing
		}
		if n.State == node.StateOffline {
			return ErrCatalogNodeOffline
		}
		period, ok := recordingFilePeriod(file)
		if !ok {
			return zlm.ErrRecordingPathInvalid
		}
		if err := s.newFileClient(n).DeleteMP4RecordFile(ctx, file.VHost, file.App, file.Stream, period, file.FileName); err != nil {
			if !errors.Is(err, zlm.ErrRecordingNotFound) {
				return err
			}
		}
	}
	return s.repo.DeleteCatalogFile(ctx, file.ID)
}

func (s *CatalogService) DeleteFiles(ctx context.Context, userID uint, fileIDs []uint64) DeleteBatchResult {
	result := DeleteBatchResult{Results: make([]DeleteFileResult, 0, len(fileIDs))}
	seen := make(map[uint64]struct{}, len(fileIDs))
	for _, fileID := range fileIDs {
		if fileID == 0 {
			continue
		}
		if _, exists := seen[fileID]; exists {
			continue
		}
		seen[fileID] = struct{}{}
		item, err := s.DeleteFile(ctx, userID, fileID)
		if err != nil {
			item.ErrorCode = catalogDeleteErrorCode(err)
			result.FailedCount++
		} else {
			result.DeletedCount++
		}
		result.Results = append(result.Results, item)
	}
	return result
}

func recordingFilePeriod(file *models.GbRecordingFile) (string, bool) {
	if file == nil {
		return "", false
	}
	if file.RecordDate != nil {
		return file.RecordDate.Format("2006-01-02"), true
	}
	if file.StartTime != nil {
		return file.StartTime.Format("2006-01-02"), true
	}
	return "", false
}

func catalogDeleteErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrRecordingFileNotFound), errors.Is(err, zlm.ErrRecordingNotFound):
		return "not_found"
	case errors.Is(err, ErrCatalogNodeMissing), errors.Is(err, ErrCatalogNodeOffline), errors.Is(err, zlm.ErrRecordingNodeUnavailable):
		return "node_unavailable"
	case errors.Is(err, zlm.ErrRecordingPathInvalid):
		return "invalid_metadata"
	default:
		return "delete_failed"
	}
}

func (s *CatalogService) CreateDownload(ctx context.Context, userID uint, fileID uint64) (DownloadTaskView, string, error) {
	if s.downloads == nil {
		return DownloadTaskView{}, "", ErrCatalogAccessUnavailable
	}
	if _, err := s.downloadableFile(ctx, userID, fileID); err != nil {
		return DownloadTaskView{}, "", err
	}
	return s.downloads.Create(userID, strconv.FormatUint(fileID, 10))
}

func (s *CatalogService) DownloadStatus(_ context.Context, userID uint, taskID string) (DownloadTaskView, error) {
	if s.downloads == nil {
		return DownloadTaskView{}, ErrCatalogAccessUnavailable
	}
	return s.downloads.Get(taskID, userID)
}

func (s *CatalogService) CancelDownload(_ context.Context, userID uint, taskID string) (DownloadTaskView, error) {
	if s.downloads == nil {
		return DownloadTaskView{}, ErrCatalogAccessUnavailable
	}
	return s.downloads.Cancel(taskID, userID)
}

func (s *CatalogService) CloseDownloads() {
	if s != nil && s.downloads != nil {
		s.downloads.Close()
	}
}

func (s *CatalogService) ClaimDownload(ctx context.Context, writer http.ResponseWriter, taskID, ticket, byteRange string, onClaimed func()) error {
	if s.downloads == nil {
		return ErrCatalogAccessUnavailable
	}
	if err := validateDownloadRange(byteRange); err != nil {
		return err
	}
	view, taskCtx, _, err := s.downloads.Claim(taskID, ticket)
	if err != nil {
		return err
	}
	if onClaimed != nil {
		onClaimed()
	}
	defer func() {
		if recoverValue := recover(); recoverValue != nil {
			s.downloads.Finish(taskID, DownloadStatusFailed, "internal")
			panic(recoverValue)
		}
	}()
	transferCtx, transferCancel := context.WithCancel(ctx)
	defer transferCancel()
	go func() {
		select {
		case <-taskCtx.Done():
			transferCancel()
		case <-transferCtx.Done():
		}
	}()
	fileID, err := strconv.ParseUint(view.FileID, 10, 64)
	if err != nil || fileID == 0 {
		s.downloads.Finish(taskID, DownloadStatusFailed, "unavailable")
		return ErrCatalogAccessRevoked
	}
	ownerUserID, ok := s.downloads.Owner(taskID)
	if !ok {
		s.downloads.Finish(taskID, DownloadStatusFailed, "unavailable")
		return ErrCatalogAccessRevoked
	}
	file, err := s.downloadableFile(transferCtx, ownerUserID, fileID)
	if err != nil {
		s.downloads.Finish(taskID, DownloadStatusFailed, downloadErrorCode(err))
		return err
	}
	nodeValue, ok := s.nodes.Get(file.NodeID)
	if !ok {
		s.downloads.Finish(taskID, DownloadStatusFailed, "node_unavailable")
		return ErrCatalogNodeMissing
	}
	if file.FileSize != nil {
		s.downloads.SetTotal(taskID, *file.FileSize)
	}
	err = s.proxy.StreamDownload(transferCtx, writer, s.newDownloader(nodeValue), ContentRequest{FilePath: file.FilePath, FileName: file.FileName, FileSize: file.FileSize, Mode: CapabilityModeDownload}, func(written uint64) { s.downloads.AddBytes(taskID, written) })
	if err != nil {
		if errors.Is(err, context.Canceled) {
			s.downloads.Finish(taskID, DownloadStatusCancelled, "cancelled")
		} else {
			s.downloads.Finish(taskID, DownloadStatusFailed, downloadErrorCode(err))
		}
		return err
	}
	s.downloads.Finish(taskID, DownloadStatusCompleted, "")
	return nil
}

func (s *CatalogService) downloadableFile(ctx context.Context, userID uint, fileID uint64) (*models.GbRecordingFile, error) {
	if s.checkPermission == nil || s.newDownloader == nil {
		return nil, ErrCatalogAccessUnavailable
	}
	allowed, err := s.checkPermission(ctx, userID, "/api/gb28181/cloud-recordings/files/:id/downloads", http.MethodPost)
	if err != nil || !allowed {
		return nil, ErrCatalogAccessRevoked
	}
	access, err := s.access(ctx, userID)
	if err != nil {
		return nil, ErrCatalogAccessRevoked
	}
	file, err := s.repo.GetCatalogFile(ctx, fileID, access.DeptIDs, access.FullAccess)
	if errors.Is(err, ErrRecordingFileNotFound) {
		return nil, ErrCatalogAccessRevoked
	}
	if err != nil {
		return nil, err
	}
	nodes := s.nodeSnapshot()
	if err := catalogAvailabilityError(CatalogAvailability(*file, nodes.known, nodes.offline, nodes.accessible)); err != nil {
		return nil, err
	}
	return file, nil
}

func downloadErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrCatalogAccessRevoked):
		return "access_revoked"
	case errors.Is(err, ErrCatalogFileMissing), errors.Is(err, ErrRecordingFileNotFound):
		return "file_missing"
	case errors.Is(err, ErrCatalogNodeMissing), errors.Is(err, ErrCatalogNodeOffline), errors.Is(err, zlm.ErrRecordingNodeUnavailable):
		return "node_unavailable"
	case errors.Is(err, ErrContentTimeout), errors.Is(err, zlm.ErrRecordingResponseTimeout), errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ErrContentRangeInvalid):
		return "range_invalid"
	default:
		return "transfer_failed"
	}
}

func (s *CatalogService) ActiveSessions(ctx context.Context, userID uint) ([]ActiveSessionDTO, error) {
	access, err := s.access(ctx, userID)
	if err != nil {
		return nil, err
	}
	sessions, err := s.repo.ListActiveCatalogSessions(ctx, access.DeptIDs, access.FullAccess)
	if err != nil {
		return nil, err
	}
	nodes := s.nodeSnapshot()
	result := make([]ActiveSessionDTO, 0, len(sessions))
	for _, session := range sessions {
		result = append(result, ActiveSessionDTO{
			ID: strconv.FormatUint(session.ID, 10), ChannelID: strconv.FormatUint(uint64(session.ChannelID), 10),
			ChannelCode: session.ChannelCode, ChannelName: session.ChannelName, DeviceID: session.DeviceID,
			Node: nodes.dto(session.NodeID), State: session.State, StartedAt: cloneTime(session.StartedAt), UpdatedAt: session.UpdatedAt,
		})
	}
	return result, nil
}

func (s *CatalogService) StopActiveSession(ctx context.Context, userID uint, sessionID uint64) (StopActiveSessionResult, error) {
	result := StopActiveSessionResult{ID: strconv.FormatUint(sessionID, 10)}
	access, err := s.access(ctx, userID)
	if err != nil {
		return result, err
	}
	sessions, err := s.repo.ListActiveCatalogSessions(ctx, access.DeptIDs, access.FullAccess)
	if err != nil {
		return result, err
	}
	var active *ActiveCatalogSession
	for i := range sessions {
		if sessions[i].ID == sessionID {
			active = &sessions[i]
			break
		}
	}
	if active == nil {
		return result, ErrRecordingSessionNotFound
	}
	if s.recordingStopper == nil {
		return result, ErrCatalogAccessUnavailable
	}
	if _, err := s.recordingStopper.StopSession(ctx, active.ChannelID, active.ID); err != nil {
		return result, err
	}
	result.ChannelID = strconv.FormatUint(uint64(active.ChannelID), 10)
	result.Stopped = true
	return result, nil
}

func (s *CatalogService) Reconciliations(ctx context.Context) ([]ReconciliationDTO, error) {
	if s.repo == nil || s.nodes == nil {
		return nil, ErrCatalogAccessUnavailable
	}
	states, err := s.repo.ListCatalogReconcileStates(ctx)
	if err != nil {
		return nil, err
	}
	nodes := s.nodeSnapshot()
	result := make([]ReconciliationDTO, 0, len(states))
	for _, state := range states {
		result = append(result, ReconciliationDTO{
			Node: nodes.dto(state.NodeID), Status: state.Status, TriggerSource: state.TriggerSource,
			EffectiveStart: cloneTime(state.EffectiveStart), EffectiveEnd: cloneTime(state.EffectiveEnd),
			StartedAt: cloneTime(state.StartedAt), FinishedAt: cloneTime(state.FinishedAt),
			CandidateCount: state.CandidateCount, SuccessCount: state.SuccessCount, FailureCount: state.FailureCount,
			DiscoveredCount: state.DiscoveredCount, InsertedCount: state.InsertedCount, UpdatedCount: state.UpdatedCount,
			MissingCount: state.MissingCount, UnattributedCount: state.UnattributedCount, UpdatedAt: state.UpdatedAt,
		})
	}
	return result, nil
}

func (s *CatalogService) TriggerReconciliation(nodeIDs []int64, start, end *time.Time) ([]int64, error) {
	if s.scheduler == nil {
		return nil, ErrCatalogAccessUnavailable
	}
	return s.scheduler.Enqueue(ReconcileTriggerManual, nodeIDs, start, end)
}

func (s *CatalogService) ListFiles(ctx context.Context, userID uint, query FileQuery) (FileDTOPage, error) {
	access, err := s.access(ctx, userID)
	if err != nil {
		return FileDTOPage{}, err
	}
	query.AllowedDeptIDs, query.FullAccess = access.DeptIDs, access.FullAccess
	nodes := s.nodeSnapshot()
	query.KnownNodeIDs, query.OfflineNodeIDs, query.AccessibleNodeIDs = nodes.known, nodes.offline, nodes.accessible
	page, err := s.repo.ListCatalogFiles(ctx, query)
	if err != nil {
		return FileDTOPage{}, err
	}
	list := make([]FileDTO, 0, len(page.Files))
	retention := s.currentRetentionDays()
	channelIDs := make([]uint, 0, len(page.Files))
	for _, file := range page.Files {
		channelIDs = append(channelIDs, file.ChannelID)
	}
	overrides := s.channelRetentionOverrides(ctx, channelIDs)
	for _, file := range page.Files {
		list = append(list, ApplyRetention(
			NewFileDTO(file, nodes.dto(file.NodeID), CatalogAvailability(file, nodes.known, nodes.offline, nodes.accessible)),
			effectiveRetentionDays(retention, overrides, file.ChannelID),
		))
	}
	return FileDTOPage{List: list, Total: page.Total, Page: page.Page, PageSize: page.PageSize}, nil
}

// FileDates 返回 [startDate, endDate) 内登记过录像的日期集合（升序）。
// 只按索引登记的 record_date 聚合，不扫文件内容；调用方按「一次一个月」查询。
func (s *CatalogService) FileDates(ctx context.Context, userID uint, query FileQuery, startDate, endDate time.Time) (FileDatesDTO, error) {
	access, err := s.access(ctx, userID)
	if err != nil {
		return FileDatesDTO{}, err
	}
	query.AllowedDeptIDs, query.FullAccess = access.DeptIDs, access.FullAccess
	nodes := s.nodeSnapshot()
	query.KnownNodeIDs, query.OfflineNodeIDs, query.AccessibleNodeIDs = nodes.known, nodes.offline, nodes.accessible
	rows, err := s.repo.ListCatalogFileDates(ctx, query, startDate, endDate)
	if err != nil {
		return FileDatesDTO{}, err
	}
	dates := make([]string, 0, len(rows))
	for _, row := range rows {
		dates = append(dates, row.Date)
	}
	return FileDatesDTO{Dates: dates}, nil
}

func (s *CatalogService) FileOptions(ctx context.Context, userID uint, query FileQuery) (CatalogOptionsDTO, error) {
	access, err := s.access(ctx, userID)
	if err != nil {
		return CatalogOptionsDTO{}, err
	}
	query.AllowedDeptIDs, query.FullAccess = access.DeptIDs, access.FullAccess
	nodes := s.nodeSnapshot()
	query.KnownNodeIDs, query.OfflineNodeIDs, query.AccessibleNodeIDs = nodes.known, nodes.offline, nodes.accessible
	result := CatalogOptionsDTO{
		Channels: make([]CatalogChannelOptionDTO, 0),
		Devices:  make([]CatalogDeviceOptionDTO, 0),
		// ⛔ 节点选项列**全部已注册节点**，不是"已有录像的节点"。
		//   原实现是 `Distinct("node_id")` 从录像表里取 ⇒ 刚接入还没出录像的节点
		//   根本不会出现在下拉里（2026-10-06 老板实测：两个流媒体节点，下拉只出一个）。
		//   口径：按平台已注册的节点全给，空节点选了返回 0 条，由前端提示"暂无录像"。
		//   `nodeSnapshot` 已按 id 升序，且包含离线/缺失态，够用来区分可用性。
		Nodes: make([]NodeDTO, 0, len(nodes.known)),
	}
	for _, nodeID := range nodes.known {
		result.Nodes = append(result.Nodes, nodes.dto(nodeID))
	}
	return result, nil
}

func (s *CatalogService) FileDetail(ctx context.Context, userID uint, fileID uint64) (FileDTO, error) {
	access, err := s.access(ctx, userID)
	if err != nil {
		return FileDTO{}, err
	}
	file, err := s.repo.GetCatalogFile(ctx, fileID, access.DeptIDs, access.FullAccess)
	if err != nil {
		return FileDTO{}, err
	}
	nodes := s.nodeSnapshot()
	overrides := s.channelRetentionOverrides(ctx, []uint{file.ChannelID})
	return ApplyRetention(
		NewFileDTO(*file, nodes.dto(file.NodeID), CatalogAvailability(*file, nodes.known, nodes.offline, nodes.accessible)),
		effectiveRetentionDays(s.currentRetentionDays(), overrides, file.ChannelID),
	), nil
}

func (s *CatalogService) IssueAccess(ctx context.Context, userID uint, fileID uint64, mode string) (AccessDTO, error) {
	if mode != CapabilityModePlay {
		return AccessDTO{}, ErrCapabilityInvalid
	}
	if s.signer == nil {
		return AccessDTO{}, ErrCatalogAccessUnavailable
	}
	access, err := s.access(ctx, userID)
	if err != nil {
		return AccessDTO{}, err
	}
	file, err := s.repo.GetCatalogFile(ctx, fileID, access.DeptIDs, access.FullAccess)
	if err != nil {
		return AccessDTO{}, err
	}
	nodes := s.nodeSnapshot()
	if err := catalogAvailabilityError(CatalogAvailability(*file, nodes.known, nodes.offline, nodes.accessible)); err != nil {
		return AccessDTO{}, err
	}
	grant, err := s.signer.Issue(strconv.FormatUint(file.ID, 10), userID, mode, file.TimeLen)
	if err != nil {
		return AccessDTO{}, err
	}
	return AccessDTO{Mode: mode, Capability: grant.Token, ExpiresAt: grant.ExpiresAt}, nil
}

func (s *CatalogService) StreamContent(ctx context.Context, writer http.ResponseWriter, fileID, capability, byteRange string) error {
	if s.signer == nil || s.checkPermission == nil || s.newDownloader == nil {
		return ErrCatalogAccessUnavailable
	}
	claims, err := s.signer.Verify(capability, fileID, CapabilityModePlay)
	if err != nil {
		return err
	}
	allowed, err := s.checkPermission(ctx, claims.UserID, fmt.Sprintf("/api/gb28181/cloud-recordings/files/%s/access", fileID), http.MethodPost)
	if err != nil || !allowed {
		return ErrCatalogAccessRevoked
	}
	access, err := s.access(ctx, claims.UserID)
	if err != nil {
		return ErrCatalogAccessRevoked
	}
	id, err := strconv.ParseUint(fileID, 10, 64)
	if err != nil || id == 0 {
		return ErrCapabilityInvalid
	}
	file, err := s.repo.GetCatalogFile(ctx, id, access.DeptIDs, access.FullAccess)
	if errors.Is(err, ErrRecordingFileNotFound) {
		return ErrCatalogAccessRevoked
	}
	if err != nil {
		return err
	}
	nodes := s.nodeSnapshot()
	if err := catalogAvailabilityError(CatalogAvailability(*file, nodes.known, nodes.offline, nodes.accessible)); err != nil {
		return err
	}
	n, ok := s.nodes.Get(file.NodeID)
	if !ok {
		return ErrCatalogNodeMissing
	}
	return s.proxy.Stream(ctx, writer, s.newDownloader(n), ContentRequest{
		FilePath: file.FilePath, FileName: file.FileName, FileSize: file.FileSize, Mode: claims.Mode, Range: byteRange,
	})
}

func (s *CatalogService) access(ctx context.Context, userID uint) (CatalogAccess, error) {
	if s.repo == nil || s.nodes == nil || s.resolveAccess == nil || userID == 0 {
		return CatalogAccess{}, ErrCatalogAccessRevoked
	}
	access, err := s.resolveAccess(ctx, userID)
	if err != nil {
		return CatalogAccess{}, err
	}
	return access, nil
}

type catalogNodeSnapshot struct {
	known      []int64
	offline    []int64
	accessible []int64
	byID       map[int64]*node.Node
}

func (s *CatalogService) nodeSnapshot() catalogNodeSnapshot {
	snapshot := catalogNodeSnapshot{byID: make(map[int64]*node.Node)}
	if s.nodes == nil {
		return snapshot
	}
	for _, n := range s.nodes.List() {
		if n == nil {
			continue
		}
		snapshot.byID[n.ID] = n
		snapshot.known = append(snapshot.known, n.ID)
		if n.State == node.StateOffline {
			snapshot.offline = append(snapshot.offline, n.ID)
		}
		if s.signer != nil && n.State != node.StateOffline && n.Host != "" && n.APIPort > 0 && n.APISecret != "" {
			snapshot.accessible = append(snapshot.accessible, n.ID)
		}
	}
	sort.Slice(snapshot.known, func(i, j int) bool { return snapshot.known[i] < snapshot.known[j] })
	sort.Slice(snapshot.offline, func(i, j int) bool { return snapshot.offline[i] < snapshot.offline[j] })
	sort.Slice(snapshot.accessible, func(i, j int) bool { return snapshot.accessible[i] < snapshot.accessible[j] })
	return snapshot
}

func (s catalogNodeSnapshot) dto(nodeID int64) NodeDTO {
	n, ok := s.byID[nodeID]
	if !ok {
		return NodeDTO{ID: strconv.FormatInt(nodeID, 10), State: AvailabilityNodeMissing}
	}
	return NodeDTO{ID: strconv.FormatInt(nodeID, 10), Name: n.Name, State: string(n.State)}
}

func catalogAvailabilityError(availability string) error {
	switch availability {
	case AvailabilityAvailable:
		return nil
	case AvailabilityNodeMissing:
		return ErrCatalogNodeMissing
	case AvailabilityNodeOffline:
		return ErrCatalogNodeOffline
	case AvailabilityFileMissing:
		return ErrCatalogFileMissing
	default:
		return ErrCatalogAccessUnavailable
	}
}
