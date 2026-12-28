package management

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/ysya/runscaler/internal/health"
	"github.com/ysya/runscaler/internal/management/contract"
	"github.com/ysya/runscaler/internal/settings"
)

type ReadAPI struct {
	Settings     settings.File
	RequestDrain func()
	operations   *operations
	Config       Config
	Snapshot     func() health.HealthResponse
}

func (api ReadAPI) handler(managerID string) authorizedHandler {
	return func(w http.ResponseWriter, r *http.Request, client Client) int {
		grants := client.Grants
		if api.operations != nil {
			if r.URL.Path == "/api/v2/settings" {
				return api.settings(w, r, client)
			}
			if code := api.operations.route(w, r, client); code != 0 {
				return code
			}
		}
		var action string
		switch r.URL.Path {
		case "/api/v2/capabilities":
		case "/api/v2/config":
			action = "config:read"
		case "/api/v2/status":
			action = "status:read"
		default:
			w.WriteHeader(http.StatusNotFound)
			return http.StatusNotFound
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return http.StatusMethodNotAllowed
		}
		if action != "" && !grants.Allows(action, "", "") {
			w.WriteHeader(http.StatusForbidden)
			return http.StatusForbidden
		}
		switch action {
		case "":
			writeJSON(w, api.capabilities(managerID, grants))
		case "config:read":
			config, revision := api.visibleConfig(grants)
			writeJSON(w, map[string]any{"config": config, "revision": revision})
		case "status:read":
			writeJSON(w, api.visibleStatus(grants))
		}
		return http.StatusOK
	}
}

func (api ReadAPI) capabilities(managerID string, g Grants) contract.Capabilities {
	actions, groups, fields := []string{}, []string{}, []string{}
	for _, action := range []string{"status:read", "config:read"} {
		if g.Allows(action, "", "") {
			actions = append(actions, action)
		}
	}
	if api.operations != nil && api.operations.canRestart(g) {
		actions = append(actions, "restart")
	}
	if api.settingsAvailable() && len(g.Fields) > 0 && g.Allows("settings:read", api.Config.ScaleSets[0].Name, "") {
		actions = append(actions, "settings:read")
		if api.operations != nil && api.operations.canRestart(g) && g.Allows("settings:write", "*", "") {
			actions = append(actions, "settings:write")
		}
	}
	if len(actions) > 0 {
		for _, ss := range api.Config.ScaleSets {
			if slices.Contains(g.Groups, "*") || slices.Contains(g.Groups, ss.Name) {
				groups = append(groups, ss.Name)
			}
		}
	}
	if g.Allows("config:read", "", "") {
		for _, field := range []string{"min_runners", "max_runners"} {
			if len(groups) > 0 && g.Allows("config:read", "", field) {
				fields = append(fields, field)
			}
		}
		for _, field := range []string{"log_level", "drain_timeout"} {
			if g.Allows("config:read", "*", field) {
				fields = append(fields, field)
			}
		}
	}
	if slices.Contains(actions, "settings:read") {
		for _, field := range g.Fields {
			if !slices.Contains(fields, field) {
				fields = append(fields, field)
			}
		}
	}
	return contract.Capabilities{ApiVersion: "v2", ManagerId: managerID, Actions: actions, Groups: groups, Fields: fields}
}

func (api ReadAPI) visibleConfig(g Grants) (map[string]any, string) {
	groups := make([]map[string]any, 0)
	for _, ss := range api.Config.ScaleSets {
		if !g.Allows("config:read", ss.Name, "") {
			continue
		}
		group := map[string]any{"name": ss.Name}
		if g.Allows("config:read", ss.Name, "min_runners") {
			group["min_runners"] = ss.MinRunners
		}
		if g.Allows("config:read", ss.Name, "max_runners") {
			group["max_runners"] = ss.MaxRunners
		}
		groups = append(groups, group)
	}
	config := map[string]any{"scale_sets": groups}
	if g.Allows("config:read", "*", "log_level") {
		config["log_level"] = api.Config.LogLevel
	}
	if g.Allows("config:read", "*", "drain_timeout") {
		config["drain_timeout"] = api.Config.DrainTimeout
	}
	public, _ := json.Marshal(config)
	return config, fmt.Sprintf("%x", sha256.Sum256(public))
}

func (api ReadAPI) visibleStatus(g Grants) map[string]any {
	sample := api.Snapshot()
	byName := make(map[string]health.ScaleSetStatus, len(sample.ScaleSets))
	for _, ss := range sample.ScaleSets {
		byName[ss.Name] = ss
	}
	groups := make([]map[string]any, 0)
	totals := map[string]int{"idle": 0, "busy": 0, "provisioning": 0, "removing": 0}
	for _, ss := range api.Config.ScaleSets {
		if !g.Allows("status:read", ss.Name, "") {
			continue
		}
		group := map[string]any{"name": ss.Name, "state": "missing"}
		if h, ok := byName[ss.Name]; ok {
			group["state"] = "reconnecting"
			if h.Ready {
				group["state"] = "ready"
			}
			if h.LastConnected != "" {
				group["last_connected"] = h.LastConnected
			}
			group["idle"], group["busy"] = h.Idle, h.Busy
			group["provisioning"], group["removing"] = h.Provisioning, h.Removing
			totals["idle"] += h.Idle
			totals["busy"] += h.Busy
			totals["provisioning"] += h.Provisioning
			totals["removing"] += h.Removing
		}
		groups = append(groups, group)
	}
	result := map[string]any{"scale_sets": groups, "totals": totals}
	if g.Allows("config:read", "", "") {
		_, result["config_revision"] = api.visibleConfig(g)
	}
	return result
}
