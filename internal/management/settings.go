package management

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ysya/runscaler/internal/settings"
)

func (api ReadAPI) settingsAvailable() bool {
	return api.Settings.Path != "" && len(api.Config.ScaleSets) == 1
}

func desiredSettings(tree map[string]any) map[string]any {
	values := map[string]any{}
	for _, key := range []string{"min_runners", "max_runners", "drain_timeout", "log_level"} {
		if v, ok := tree[strings.ReplaceAll(key, "_", "-")]; ok {
			values[key] = v
		}
	}
	return values
}

func projectedSettings(tree map[string]any, g Grants) (map[string]any, string) {
	values := desiredSettings(tree)
	for key := range values {
		if !g.Allows("settings:read", "", key) {
			delete(values, key)
		}
	}
	body, _ := json.Marshal(values)
	return values, fmt.Sprintf("\"%x\"", sha256.Sum256(body))
}

func matchesActive(active Config, desired string) bool {
	if len(active.ScaleSets) != 1 {
		return false
	}
	ss := active.ScaleSets[0]
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(desired), &fields) != nil || len(fields) == 0 {
		return false
	}
	for key, raw := range fields {
		switch key {
		case "drain_timeout":
			var timeout string
			if json.Unmarshal(raw, &timeout) != nil {
				return false
			}
			want, err := time.ParseDuration(timeout)
			actual, parseErr := time.ParseDuration(active.DrainTimeout)
			if err != nil || parseErr != nil || actual != want {
				return false
			}
		case "min_runners", "max_runners", "log_level":
			value := map[string]any{"min_runners": ss.MinRunners, "max_runners": ss.MaxRunners, "log_level": active.LogLevel}[key]
			data, err := json.Marshal(value)
			if err != nil || string(data) != string(raw) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (api ReadAPI) settings(w http.ResponseWriter, r *http.Request, c Client) int {
	fail := func(code int) int { w.WriteHeader(code); return code }
	if r.Method != "GET" && r.Method != "PATCH" {
		w.Header().Set("Allow", "GET, PATCH")
		return fail(405)
	}
	if !api.settingsAvailable() {
		return fail(409)
	}
	g := c.Grants
	name := api.Config.ScaleSets[0].Name
	if !g.Allows("settings:read", name, "") || len(g.Fields) == 0 {
		return fail(403)
	}
	if r.Method == "GET" {
		tree, _, err := api.Settings.Read()
		if errors.Is(err, settings.ErrMultiple) {
			return fail(409)
		}
		if err != nil {
			return fail(503)
		}
		if tree["name"] != name {
			return fail(409)
		}
		values, etag := projectedSettings(tree, g)
		w.Header().Set("ETag", etag)
		writeJSON(w, values)
		return 200
	}
	ops := api.operations
	if !ops.canRestart(g) || !g.Allows("settings:write", name, "") {
		return fail(403)
	}
	if len(r.Header.Values("If-Match")) != 1 || r.Header.Get("If-Match") == "" {
		return fail(428)
	}
	match := r.Header.Get("If-Match")
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || len(keys[0]) != 36 || uuid.Validate(keys[0]) != nil {
		return fail(400)
	}
	fields, code := decodeSettings(r, g)
	if code != 200 {
		return fail(code)
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return fail(400)
	}
	fingerprint := sha256.Sum256([]byte("settings\n" + match + "\n" + string(data)))
	desired := string(data)
	op, created, code := ops.reserve(r.Context(), c.ID, keys[0], fingerprint, true, &desired)
	if !created {
		return ops.respond(w, op, false, code)
	}
	err = api.Settings.Update(r.Context(), func(tree map[string]any) error {
		_, current := projectedSettings(tree, g)
		if current != match || tree["name"] != name {
			return settings.ErrChanged
		}
		for field, value := range fields {
			tree[strings.ReplaceAll(field, "_", "-")] = value
		}
		return nil
	})
	if err != nil {
		// A failed validation or replacement did not dispatch a drain.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer cancel()
		if _, dbErr := ops.store.db.ExecContext(ctx, "DELETE FROM operations WHERE id=? AND state='queued'", op.ID); dbErr != nil {
			return fail(503)
		}
		if errors.Is(err, settings.ErrChanged) {
			return fail(412)
		}
		if errors.Is(err, settings.ErrMultiple) {
			return fail(409)
		}
		if errors.Is(err, settings.ErrInvalid) {
			return fail(422)
		}
		return fail(503)
	}
	return ops.respond(w, op, true, code)
}

func decodeSettings(r *http.Request, g Grants) (map[string]any, int) {
	dec := json.NewDecoder(r.Body)
	first, err := dec.Token()
	if err != nil || first != json.Delim('{') {
		return nil, 400
	}
	fields := map[string]any{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, 400
		}
		key, ok := token.(string)
		if !ok {
			return nil, 400
		}
		if _, dup := fields[key]; dup {
			return nil, 400
		}
		if !g.Allows("settings:write", "*", key) {
			return nil, 403
		}
		var raw json.RawMessage
		if dec.Decode(&raw) != nil || string(raw) == "null" {
			return nil, 400
		}
		switch key {
		case "min_runners", "max_runners":
			if key == "min_runners" && string(raw) == `"auto"` {
				fields[key] = "auto"
				continue
			}
			var n int
			if json.Unmarshal(raw, &n) != nil {
				return nil, 400
			}
			field := "minRunners"
			if key == "max_runners" {
				field = "maxRunners"
			}
			if settings.ValidateLimit(field, n) != nil {
				return nil, 422
			}
			fields[key] = n
		case "drain_timeout", "log_level":
			var value string
			if json.Unmarshal(raw, &value) != nil {
				return nil, 400
			}
			if key == "drain_timeout" && settings.ValidateDrainTimeout(value) != nil {
				return nil, 422
			}
			if key == "log_level" && settings.ValidateLogLevel(value) != nil {
				return nil, 422
			}
			fields[key] = value
		default:
			return nil, 400
		}
	}
	if _, err := dec.Token(); err != nil || len(fields) == 0 {
		return nil, 400
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, 400
	}
	return fields, 200
}
