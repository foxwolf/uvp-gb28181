package trace

import (
	"container/list"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

const maxLiveBusinessRequests = 8192

// Only the collector writer accesses this cache. Keep transaction metadata, never
// raw SIP bodies. Age and capacity bound memory even during a storage outage.
type liveBusinessCache struct {
	order list.List
	byKey map[responseTransactionKey]map[*list.Element]struct{}
}

type liveBusinessEntry struct {
	key responseTransactionKey
	row gbmodels.GbSipTraceMessage
}

func (c *liveBusinessCache) removeOldest() {
	first := c.order.Front()
	request := first.Value.(liveBusinessEntry)
	delete(c.byKey[request.key], first)
	if len(c.byKey[request.key]) == 0 {
		delete(c.byKey, request.key)
	}
	c.order.Remove(first)
}

func (c *liveBusinessCache) correlate(event Event, metadata *SIPMetadata) {
	for first := c.order.Front(); first != nil; first = c.order.Front() {
		if !first.Value.(liveBusinessEntry).row.OccurredAt.Before(event.OccurredAt.Add(-responseCorrelationWindow)) {
			break
		}
		c.removeOldest()
	}
	identity := StoredEvent{
		OccurredAt: event.OccurredAt, Direction: event.Direction,
		DeviceID: metadata.DeviceID, LocalAddr: event.LocalAddr, RemoteAddr: event.RemoteAddr,
		CallID: metadata.CallID, CSeq: metadata.CSeq, CSeqMethod: metadata.CSeqMethod,
		StatusCode: metadata.StatusCode, ResponseBodyEmpty: metadata.ResponseBodyEmpty,
	}
	if metadata.StatusCode != 0 {
		key, ok := responseKey(identity)
		if !ok {
			return
		}
		matches := []gbmodels.GbSipTraceMessage{}
		for entry := range c.byKey[key] {
			row := entry.Value.(liveBusinessEntry).row
			if requestMatchesResponse(row, key, identity) {
				matches = append(matches, row)
			}
		}
		if business, ok := uniqueRequestBusiness(matches); ok {
			metadata.BusinessCode, metadata.BusinessType, metadata.BusinessConfidence = business.Code, business.Label, business.Confidence
		}
		return
	}
	if event.Malformed || metadata.ParseError != "" {
		return
	}
	// Derive the exact request-side key using the existing persisted correlation rules.
	identity.StatusCode, identity.ResponseBodyEmpty = 200, true
	if event.Direction == DirectionInbound {
		identity.Direction = DirectionOutbound
	} else {
		identity.Direction = DirectionInbound
	}
	key, ok := responseKey(identity)
	if !ok {
		return
	}
	if c.byKey == nil {
		c.byKey = make(map[responseTransactionKey]map[*list.Element]struct{})
	}
	if c.byKey[key] == nil {
		c.byKey[key] = make(map[*list.Element]struct{})
	}
	row := gbmodels.GbSipTraceMessage{
		OccurredAt: event.OccurredAt, Direction: string(event.Direction),
		DeviceID: metadata.DeviceID, LocalAddr: event.LocalAddr, RemoteAddr: event.RemoteAddr,
		CallID: metadata.CallID, CSeq: metadata.CSeq, CSeqMethod: metadata.CSeqMethod, Method: metadata.Method,
		BusinessCode: string(metadata.BusinessCode), BusinessType: metadata.BusinessType, BusinessConfidence: metadata.BusinessConfidence,
	}
	entry := c.order.PushBack(liveBusinessEntry{key: key, row: row})
	c.byKey[key][entry] = struct{}{}
	for c.order.Len() > maxLiveBusinessRequests {
		c.removeOldest()
	}
}
