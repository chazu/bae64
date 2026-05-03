package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/chazu/bae64/internal/auth"
	"github.com/chazu/bae64/internal/store"
	"github.com/chazu/bae64/proto"
)

const (
	ShipperBatchSize   = 100
	ShipperActiveDelay = 5 * time.Second
	ShipperIdleDelay   = 30 * time.Second
	ShipperBackoffMax  = 60 * time.Second
)

type Shipper struct {
	Client     *http.Client
	ServerBase string
	Token      []byte
	Logger     *slog.Logger

	stores []*store.Store
}

// AddStore registers a store whose outbox should be drained.
func (s *Shipper) AddStore(st *store.Store) {
	s.stores = append(s.stores, st)
}

// Run loops until ctx is cancelled, draining each store's outbox.
func (s *Shipper) Run(ctx context.Context) error {
	delay := ShipperActiveDelay
	backoff := ShipperActiveDelay
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}

		anyShipped, err := s.drainAll(ctx)
		switch {
		case err != nil:
			s.Logger.Warn("shipper drain", "err", err)
			backoff *= 2
			if backoff > ShipperBackoffMax {
				backoff = ShipperBackoffMax
			}
			delay = backoff
		case anyShipped:
			delay = ShipperActiveDelay
			backoff = ShipperActiveDelay
		default:
			delay = ShipperIdleDelay
			backoff = ShipperActiveDelay
		}
	}
}

func (s *Shipper) drainAll(ctx context.Context) (bool, error) {
	any := false
	for _, st := range s.stores {
		shipped, err := s.drainStore(ctx, st)
		if err != nil {
			return any, err
		}
		if shipped {
			any = true
		}
	}
	return any, nil
}

func (s *Shipper) drainStore(ctx context.Context, st *store.Store) (bool, error) {
	rows, err := st.NextBatch(ctx, ShipperBatchSize)
	if err != nil {
		return false, fmt.Errorf("next batch: %w", err)
	}
	if len(rows) == 0 {
		return false, nil
	}

	batch := proto.EventBatch{AppID: st.AppID()}
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		batch.Events = append(batch.Events, proto.EventBatchItem{
			ID:        r.ID,
			Kind:      r.Kind,
			Payload:   r.Payload,
			CreatedAt: r.CreatedAt,
		})
		ids = append(ids, r.ID)
	}

	body, _ := json.Marshal(batch)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		s.ServerBase+"/events", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.HeaderName, auth.EncodeHeader(s.Token))

	resp, err := s.Client.Do(req)
	if err != nil {
		return false, fmt.Errorf("transport: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return false, fmt.Errorf("events status %d", resp.StatusCode)
	}

	if err := st.MarkShipped(ctx, ids); err != nil {
		// Server has them but we couldn't mark; will re-ship next round.
		// At-least-once delivery; server-side dedup not in scope for M2.
		return true, fmt.Errorf("mark shipped: %w", err)
	}
	s.Logger.Debug("shipped events", "app_id", st.AppID(), "count", len(rows))
	return true, nil
}
