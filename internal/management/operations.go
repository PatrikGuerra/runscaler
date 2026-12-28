package management

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ysya/runscaler/internal/management/contract"
)

type operations struct {
	active Config
	store  *Store
	boot   string
	drain  func()
	ready  func() bool
	logger *slog.Logger
}

type operation = contract.Operation

func (s *Store) startOperations(supervised bool, api ReadAPI, logger *slog.Logger) (*operations, error) {
	ops := &operations{store: s, boot: uuid.NewString(), logger: logger}
	if supervised {
		ops.drain = api.RequestDrain
	}
	ops.active = api.Config
	ops.ready = func() bool {
		if api.Snapshot == nil || len(api.Config.ScaleSets) == 0 {
			return false
		}
		snapshot := api.Snapshot()
		if snapshot.Status != "ok" || len(snapshot.ScaleSets) != len(api.Config.ScaleSets) {
			return false
		}
		for _, group := range snapshot.ScaleSets {
			if !group.Ready {
				return false
			}
		}
		return true
	}
	// An accepted response alone cannot prove the drain callback ran.
	_, err := s.db.Exec("UPDATE operations SET state='indeterminate' WHERE state='queued' AND boot<>?", ops.boot)
	return ops, err
}

func (ops *operations) canRestart(g Grants) bool {
	return ops.drain != nil && g.Allows("restart", "*", "")
}

func (ops *operations) reconcile(ctx context.Context) error {
	var desired sql.NullString
	err := ops.store.db.QueryRowContext(ctx, "SELECT desired FROM operations WHERE state='draining' AND boot<>?", ops.boot).Scan(&desired)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || !ops.ready() {
		return err
	}
	state := "succeeded"
	if desired.Valid && !matchesActive(ops.active, desired.String) {
		state = "indeterminate"
	}
	_, err = ops.store.db.ExecContext(ctx, "UPDATE operations SET state=? WHERE state='draining' AND boot<>?", state, ops.boot)
	return err
}

func (ops *operations) route(w http.ResponseWriter, r *http.Request, c Client) int {
	const prefix = "/api/v2/operations/"
	fail := func(code int) int { w.WriteHeader(code); return code }
	if strings.HasPrefix(r.URL.Path, prefix) {
		if r.Method != "GET" {
			w.Header().Set("Allow", "GET")
			return fail(405)
		}
		if err := ops.reconcile(r.Context()); err != nil {
			return fail(503)
		}
		var op operation
		err := ops.store.db.QueryRowContext(r.Context(), "SELECT id,state FROM operations WHERE id=? AND actor=?", strings.TrimPrefix(r.URL.Path, prefix), c.ID).Scan(&op.ID, &op.State)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(404)
		}
		if err != nil {
			return fail(503)
		}
		writeJSON(w, op)
		return 200
	}
	if r.URL.Path != "/api/v2/actions/restart" {
		return 0
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		return fail(405)
	}
	if !ops.canRestart(c.Grants) {
		return fail(403)
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || len(keys[0]) != 36 || uuid.Validate(keys[0]) != nil {
		return fail(400)
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return fail(400)
	}
	op, created, code := ops.queue(r.Context(), c.ID, keys[0], body)
	return ops.respond(w, op, created, code)
}

func (ops *operations) respond(w http.ResponseWriter, op operation, created bool, code int) int {
	if code != 202 {
		w.WriteHeader(code)
		return code
	}
	w.Header().Set("Location", "/api/v2/operations/"+op.ID)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	writeJSON(w, op)
	if created {
		// A client disconnect must not cancel an already committed operation.
		_ = http.NewResponseController(w).Flush()
		ops.drain()
		if _, err := ops.store.db.Exec("UPDATE operations SET state='draining' WHERE id=? AND state='queued'", op.ID); err != nil {
			ops.logger.Warn("Could not record drain dispatch")
		}
	}
	return code
}

func (ops *operations) queue(ctx context.Context, actor, key string, body []byte) (operation, bool, int) {
	var empty map[string]any
	valid := json.Unmarshal(body, &empty) == nil && empty != nil && len(empty) == 0
	return ops.reserve(ctx, actor, key, sha256.Sum256([]byte("restart\n{}")), valid, nil)
}

func (ops *operations) reserve(ctx context.Context, actor, key string, digest [32]byte, valid bool, desired *string) (operation, bool, int) {
	if err := ops.reconcile(ctx); err != nil {
		return operation{}, false, 503
	}
	tx, err := ops.store.db.BeginTx(ctx, nil)
	if err != nil {
		return operation{}, false, 503
	}
	defer func() { _ = tx.Rollback() }()
	var op operation
	var previous []byte
	err = tx.QueryRowContext(ctx, "SELECT id,state,fingerprint FROM operations WHERE actor=? AND intent=?", actor, key).Scan(&op.ID, &op.State, &previous)
	if err == nil {
		if !valid || !bytes.Equal(previous, digest[:]) {
			return operation{}, false, 409
		}
		return op, false, 202
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return operation{}, false, 503
	}
	if !valid {
		return operation{}, false, 400
	}
	var pending bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM operations WHERE state IN ('queued','draining','indeterminate'))").Scan(&pending); err != nil {
		return operation{}, false, 503
	}
	if pending {
		return operation{}, false, 409
	}
	op = operation{ID: uuid.NewString(), State: "queued"}
	_, err = tx.ExecContext(ctx, `INSERT INTO operations(id,actor,intent,fingerprint,boot,state,created_at,desired)
        VALUES(?,?,?,?,?,?,?,?)`, op.ID, actor, key, digest[:], ops.boot, op.State, time.Now().Unix(), desired)
	if err != nil || tx.Commit() != nil {
		return operation{}, false, 503
	}
	return op, true, 202
}
