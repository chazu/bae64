package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/chazu/bae64/proto"
)

// TokenPath is where bae64d caches its biscuit token between runs.
func TokenPath(stateDir string) string {
	return filepath.Join(stateDir, "token")
}

// LoadToken reads a previously persisted token. Returns (nil, nil) if absent.
func LoadToken(stateDir string) ([]byte, error) {
	b, err := os.ReadFile(TokenPath(stateDir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return b, nil
}

func SaveToken(stateDir string, tok []byte) error {
	return os.WriteFile(TokenPath(stateDir), tok, 0o600)
}

// Enroll posts to the server's /enroll endpoint over the supplied client
// (which must be configured to dial via tsnet so the server's WhoIs
// recognises us). On success returns the minted token.
func Enroll(ctx context.Context, hc *http.Client, serverBase, deviceID, version string) (*proto.EnrollResponse, error) {
	body, _ := json.Marshal(proto.EnrollRequest{DeviceID: deviceID, Version: version})

	url := serverBase + "/enroll"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("enroll transport: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("enroll: status %d", resp.StatusCode)
	}
	var er proto.EnrollResponse
	if err := json.NewDecoder(resp.Body).Decode(&er); err != nil {
		return nil, fmt.Errorf("enroll decode: %w", err)
	}
	return &er, nil
}
