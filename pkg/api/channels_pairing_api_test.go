package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	ichannels "github.com/Sterlites/RDxClaw/internal/channels"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelsAndPairingEndpoints(t *testing.T) {
	dir := t.TempDir()
	store := ichannels.NewPairingStore(filepath.Join(dir, "pairing.json"))
	_, code, err := store.CheckOrRequestPairing("telegram", "999|alice", "Alice", "999")
	require.NoError(t, err)

	srv := NewServer(nil, nil, nil, dir, ServerConfig{APIKey: "secret"})
	srv.SetPairingStore(store)
	srv.SetChannelStatusProvider(func() []ichannels.ChannelStatus {
		return []ichannels.ChannelStatus{
			{Name: "telegram", Enabled: true, Connected: true, Details: "long-polling active", UpdatedAt: time.Now()},
			{Name: "whatsapp", Enabled: true, Connected: false, QRCode: "2@mock-qr-code", Details: "awaiting QR scan", UpdatedAt: time.Now()},
		}
	})

	// 1. GET /v1/channels returns both channel statuses, QR code, and pending pairing request
	req := httptest.NewRequest(http.MethodGet, "/v1/channels", nil)
	rr := httptest.NewRecorder()
	srv.handleChannelsStatus(rr, req)
	assert.Equal(t, http.StatusOK, rr.Code)

	var resp struct {
		Channels        []ichannels.ChannelStatus  `json:"channels"`
		PendingPairings []ichannels.PairingRequest `json:"pending_pairings"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	require.Len(t, resp.Channels, 2)
	assert.Equal(t, "2@mock-qr-code", resp.Channels[1].QRCode)
	require.Len(t, resp.PendingPairings, 1)
	assert.Equal(t, code, resp.PendingPairings[0].Code)

	// 2. POST /v1/pairing/{code}/approve approves the sender
	reqA := httptest.NewRequest(http.MethodPost, "/v1/pairing/"+code+"/approve", nil)
	reqA.SetPathValue("code", code)
	rrA := httptest.NewRecorder()
	srv.handleApprovePairing(rrA, reqA)
	assert.Equal(t, http.StatusOK, rrA.Code)
	assert.True(t, store.IsAllowed("telegram", "999|alice"))
	assert.Empty(t, store.ListPending())

	// 3. POST /v1/pairing/{code}/reject removes a pending request
	_, code2, err := store.CheckOrRequestPairing("whatsapp", "15550001111", "Bob", "15550001111@s.whatsapp.net")
	require.NoError(t, err)
	reqR := httptest.NewRequest(http.MethodPost, "/v1/pairing/"+code2+"/reject", nil)
	reqR.SetPathValue("code", code2)
	rrR := httptest.NewRecorder()
	srv.handleRejectPairing(rrR, reqR)
	assert.Equal(t, http.StatusOK, rrR.Code)
	assert.False(t, store.IsAllowed("whatsapp", "15550001111"))
	assert.Empty(t, store.ListPending())
}
