package config

import (
	"log/slog"
	"strings"

	"gopkg.in/yaml.v2"
)

// renamedKey is a configuration key that was renamed. The v2 pre-releases
// used camelCase for some keys; they were renamed to snake_case like the
// rest of the configuration.
type renamedKey struct {
	section []string
	old     string
	new     string
}

var renamedKeys = []renamedKey{
	{[]string{"logstash"}, "httpTimeout", "http_timeout"},
	{[]string{"kubernetes"}, "kubeConfig", "kubeconfig"},
	{[]string{"kubernetes"}, "resyncPeriod", "resync_period"},
	{[]string{"kubernetes"}, "scrapeInterval", "scrape_interval"},
	{[]string{"kubernetes"}, "logstashURLAnnotation", "logstash_url_annotation"},
	{[]string{"kubernetes"}, "logstashUsernameAnnotation", "logstash_username_annotation"},
	{[]string{"kubernetes"}, "logstashPasswordAnnotation", "logstash_password_annotation"},
	{[]string{"kubernetes", "resources", "pods"}, "annotationPrefix", "annotation_prefix"},
	{[]string{"kubernetes", "resources", "services"}, "annotationPrefix", "annotation_prefix"},
}

// renameDeprecatedKeys replaces the old names of renamed keys with the new
// ones and logs a warning for each. When both names are set, the new one
// wins. Content without old names is returned unchanged.
func renameDeprecatedKeys(data []byte) ([]byte, error) {
	var document yaml.MapSlice
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, err
	}

	renamed := false
	for _, key := range renamedKeys {
		document = updateSection(document, key.section, func(section yaml.MapSlice) yaml.MapSlice {
			oldIndex, hasNew := -1, false
			for i, item := range section {
				switch item.Key {
				case key.old:
					oldIndex = i
				case key.new:
					hasNew = true
				}
			}
			if oldIndex < 0 {
				return section
			}

			renamed = true
			path := strings.Join(key.section, ".")
			if hasNew {
				slog.Warn("ignoring deprecated configuration key, the new key is set",
					"key", path+"."+key.old, "replacement", path+"."+key.new)
				return append(section[:oldIndex], section[oldIndex+1:]...)
			}
			slog.Warn("configuration key is deprecated, use the new name",
				"key", path+"."+key.old, "replacement", path+"."+key.new)
			section[oldIndex].Key = key.new
			return section
		})
	}

	if !renamed {
		return data, nil
	}
	return yaml.Marshal(document)
}

// updateSection applies update to the mapping at the path and returns the
// document. Documents without a mapping at the path are returned unchanged.
func updateSection(document yaml.MapSlice, path []string, update func(yaml.MapSlice) yaml.MapSlice) yaml.MapSlice {
	if len(path) == 0 {
		return update(document)
	}
	for i, item := range document {
		if item.Key != path[0] {
			continue
		}
		if mapping, ok := item.Value.(yaml.MapSlice); ok {
			document[i].Value = updateSection(mapping, path[1:], update)
		}
		break
	}
	return document
}
