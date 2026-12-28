package inbox

import "github.com/ysya/runscaler/internal/settings"

type EditableConfig = settings.EditableConfig

func editableFrom(tree map[string]any) EditableConfig {
	return settings.EditableFrom(tree)
}

func str(v any) string {
	s, _ := v.(string)
	return s
}
