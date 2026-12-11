package trace

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDeviceScopeIncludesChannelsAndIsolatesOtherDevices(t *testing.T) {
	db := newRelationalStoreTestDB(t)
	require.NoError(t, db.Exec("CREATE TABLE gb_channel (device_id TEXT, channel_id TEXT, deleted_at DATETIME)").Error)
	require.NoError(t, db.Exec("INSERT INTO gb_channel (device_id, channel_id) VALUES ('device-a','channel-a'), ('device-b','channel-b')").Error)
	store, err := NewRelationalStore(db)
	require.NoError(t, err)
	at := time.Now().UTC()
	require.NoError(t, store.InsertBatch(t.Context(), []StoredEvent{
		testRelationalEvent("019f7a0c-a48d-7ddb-a44d-30a8ab2eed31", at, "device-a", "register", "REGISTER", 0),
		testRelationalEvent("019f7a0c-a48d-7ddb-a44d-30a8ab2eed32", at, "channel-a", "play", "INVITE", 200),
		testRelationalEvent("019f7a0c-a48d-7ddb-a44d-30a8ab2eed33", at, "channel-b", "other", "INVITE", 200),
	}))
	filter := MessageFilter{From: at.Add(-time.Minute), To: at.Add(time.Minute), OwnerDeviceID: "device-a", Limit: 10}
	page, err := store.ListMessages(t.Context(), filter)
	require.NoError(t, err)
	require.Len(t, page.Items, 2)
	for _, event := range page.Items {
		require.Contains(t, []string{"device-a", "channel-a"}, event.DeviceID)
	}
	// A newly discovered channel must be included without recreating a static scope list.
	require.NoError(t, db.Exec("UPDATE gb_channel SET device_id = 'device-b' WHERE channel_id = 'channel-a'").Error)
	page, err = store.ListMessages(t.Context(), filter)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, "device-a", page.Items[0].DeviceID)
}
