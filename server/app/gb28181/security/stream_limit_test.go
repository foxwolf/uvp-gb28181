package security

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStreamAdmissionLargeMessageAndBodyCRLF(t *testing.T) {
	for _, transport := range []string{"TCP", "TLS"} {
		t.Run(transport, func(t *testing.T) {
			p := DefaultPolicy()
			p.MaxPacketBytes = 65536 // existing installations persist the datagram default
			props := admissionTCPProps(5060)
			props.Transport = transport
			a := NewAdmission(p, nil, nil, nil)
			first := admissionSIPFrame(transport, "MESSAGE", "source", "catalog", strings.Repeat("x", 77000)+"\r\nend")
			next := admissionSIPFrame(transport, "MESSAGE", "source", "next", "ok")
			cut := len(first) - 5
			for _, part := range [][]byte{first[:1024], first[1024:cut], first[cut : cut+2]} {
				out, err := a.Filter(props, part)
				require.NoError(t, err)
				require.Empty(t, out)
			}
			out, err := a.Filter(props, append(bytes.Clone(first[cut+2:]), next...))
			require.NoError(t, err)
			require.True(t, bytes.Equal(append(first, next...), out))
			require.Zero(t, a.Dropped())
		})
	}
}

func TestStreamAdmissionRejectsOversizeEvenInObserveMode(t *testing.T) {
	for _, ip := range []string{"10.2.3.4", "198.51.100.10"} {
		p := DefaultPolicyWithMode(ModeObserve)
		p.MaxPacketBytes = 512
		r := NewRuntime(p, nil, nil, nil)
		props := admissionTCPPropsAt(ip, 5060)
		raw := admissionSIPFrame("TCP", "MESSAGE", "source", "large", strings.Repeat("x", 600))
		out, err := r.Admission().Filter(props, raw)
		require.NoError(t, err)
		require.Empty(t, out)
		events := r.Events()
		require.Len(t, events, 1)
		require.Equal(t, ReasonPacketTooLarge, events[0].Reason)
		require.Equal(t, ActionDrop, events[0].Action)
		require.EqualValues(t, 1, r.Admission().Dropped())
		require.Empty(t, r.Bans())
	}
}

func TestStreamLimitsWithPersistedPolicy(t *testing.T) {
	store := NewGormStore(newSecurityStoreTestDB(t))
	p := DefaultPolicyWithMode(ModeObserve)
	for _, tc := range []struct {
		limit int
		pass  bool
	}{{65536, true}, {32 * 1024, false}, {128 * 1024, true}} {
		p.MaxPacketBytes = tc.limit
		require.NoError(t, store.SavePolicy(t.Context(), p, "42"))
		loaded, err := store.LoadPolicy(t.Context())
		require.NoError(t, err)
		require.Equal(t, p.MaxPacketBytes, loaded.MaxPacketBytes)
		a := NewAdmission(loaded, nil, nil, nil)
		packet := admissionSIPFrame("TCP", "MESSAGE", "source", "db", strings.Repeat("x", 77000))
		out, err := a.Filter(admissionTCPProps(5060), packet)
		require.NoError(t, err)
		require.Equal(t, tc.pass, bytes.Equal(packet, out))
	}
}
