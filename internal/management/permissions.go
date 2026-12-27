package management

import (
	"errors"
	"slices"
	"strings"
)

type Grants struct {
	Actions []string `json:"actions"`
	Groups  []string `json:"groups"`
	Fields  []string `json:"fields"`
}

func (g Grants) validate() error {
	for _, action := range g.Actions {
		switch action {
		case "status:read", "config:read", "settings:read", "settings:write", "restart":
		default:
			return errors.New("unknown management action")
		}
	}
	for _, group := range g.Groups {
		if strings.TrimSpace(group) == "" || strings.Contains(group, "*") && group != "*" {
			return errors.New("invalid management group")
		}
	}
	for _, field := range g.Fields {
		switch field {
		case "min_runners", "max_runners", "log_level", "drain_timeout":
		default:
			return errors.New("invalid management field")
		}
	}
	return nil
}

func (g Grants) Allows(action, group, field string) bool {
	if !slices.Contains(g.Actions, action) {
		return false
	}
	if group != "" && !slices.Contains(g.Groups, "*") && !slices.Contains(g.Groups, group) {
		return false
	}
	return field == "" || slices.Contains(g.Fields, field)
}
