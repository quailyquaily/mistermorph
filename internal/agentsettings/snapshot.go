package agentsettings

import (
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/spf13/viper"
)

// Reader is the read-only configuration surface used by the agent settings
// HTTP routes. Implementations are treated as immutable after construction.
type Reader interface {
	llmutil.ConfigReader
	Get(string) any
	GetBool(string) bool
	GetDuration(string) time.Duration
	GetInt(string) int
	GetInt64(string) int64
	GetStringSlice(string) []string
	IsSet(string) bool
	AllSettings() map[string]any
	ConfigFileUsed() string
}

// ReaderSnapshot owns a detached Viper instance and exposes only read methods.
// This prevents route handlers from following a process-global or reloadable
// Viper pointer after their runtime has been constructed.
//
// The detached instance holds every setting as one merged layer, so it cannot tell a key written
// in the config from one a default or an environment variable gave. The snapshot therefore keeps
// the source's config layer beside it (InConfig, ConfigValue) when the source can tell: a Viper,
// or another snapshot.
type ReaderSnapshot struct {
	reader     *viper.Viper
	configFile string
	// layered reports whether the source told its config layer apart; config is then that layer,
	// by lower-case dotted key of each leaf.
	layered bool
	config  map[string]any
}

// configLayerReader is a source that tells which keys its config holds (a Viper, a snapshot).
type configLayerReader interface {
	InConfig(string) bool
}

// configValueReader is a source that gives a key's value as its config holds it (a snapshot).
type configValueReader interface {
	ConfigValue(string) (any, bool)
}

func NewReaderSnapshot(source Reader) *ReaderSnapshot {
	reader := viper.New()
	configdefaults.Apply(reader)
	snapshot := &ReaderSnapshot{reader: reader}
	if source != nil {
		// AllSettings is produced by Viper itself, so MergeConfigMap receives a
		// map shape it already accepts. Defaults remain in place for omitted keys.
		settings := source.AllSettings()
		_ = reader.MergeConfigMap(settings)
		snapshot.configFile = source.ConfigFileUsed()
		snapshot.config, snapshot.layered = configLayerOf(source, settings)
	}
	return snapshot
}

// configLayerOf is the config layer of source: each leaf key of settings that source's config
// holds, with the value the config has for it. ok is false when source cannot tell.
func configLayerOf(source Reader, settings map[string]any) (layer map[string]any, ok bool) {
	in, ok := source.(configLayerReader)
	if !ok {
		return nil, false
	}
	valuer, _ := source.(configValueReader)
	layer = map[string]any{}
	sections := map[string]any{}
	var walk func(prefix string, node map[string]any)
	walk = func(prefix string, node map[string]any) {
		for name, merged := range node {
			key := strings.ToLower(name)
			if prefix != "" {
				key = prefix + "." + key
			}
			if child, isMap := merged.(map[string]any); isMap && len(child) > 0 {
				walk(key, child)
				continue
			}
			if !in.InConfig(key) {
				continue
			}
			if valuer != nil {
				if value, found := valuer.ConfigValue(key); found {
					layer[key] = value
				}
				continue
			}
			layer[key] = configLayerValue(source, sections, key, merged)
		}
	}
	walk("", settings)
	return layer, true
}

// configLayerValue is key as the config of a Viper holds it. Asked for a nested key, a Viper with
// an automatic environment answers with the variable named after it; asked for the key's whole
// top-level section, it answers with the config's own map, which no variable stands in for. A
// key the section does not give (a top-level key, a section an override shadows) keeps merged,
// the value the source reads.
func configLayerValue(source Reader, sections map[string]any, key string, merged any) any {
	path := strings.Split(key, ".")
	if len(path) < 2 {
		return merged
	}
	section, seen := sections[path[0]]
	if !seen {
		section = source.Get(path[0])
		sections[path[0]] = section
	}
	node := section
	for _, part := range path[1:] {
		table, isMap := node.(map[string]any)
		if !isMap {
			return merged
		}
		next, found := table[part]
		if !found {
			for name, value := range table {
				if strings.EqualFold(name, part) {
					next, found = value, true
					break
				}
			}
		}
		if !found {
			return merged
		}
		node = next
	}
	return node
}

func (s *ReaderSnapshot) GetString(key string) string {
	return s.reader.GetString(key)
}

func (s *ReaderSnapshot) Get(key string) any {
	return s.reader.Get(key)
}

func (s *ReaderSnapshot) GetBool(key string) bool {
	return s.reader.GetBool(key)
}

func (s *ReaderSnapshot) GetDuration(key string) time.Duration {
	return s.reader.GetDuration(key)
}

func (s *ReaderSnapshot) GetInt(key string) int {
	return s.reader.GetInt(key)
}

func (s *ReaderSnapshot) GetInt64(key string) int64 {
	return s.reader.GetInt64(key)
}

func (s *ReaderSnapshot) GetStringSlice(key string) []string {
	return append([]string(nil), s.reader.GetStringSlice(key)...)
}

func (s *ReaderSnapshot) IsSet(key string) bool {
	return s.reader.IsSet(key)
}

// InConfig reports whether the source's config holds key (or a key under it), not merely a
// default or an environment variable. A snapshot of a source that could not tell answers for its
// own merged settings, where every key is in the config.
func (s *ReaderSnapshot) InConfig(key string) bool {
	if !s.layered {
		return s.reader.InConfig(key)
	}
	key = strings.ToLower(strings.TrimSpace(key))
	if _, ok := s.config[key]; ok {
		return true
	}
	prefix := key + "."
	for held := range s.config {
		if strings.HasPrefix(held, prefix) {
			return true
		}
	}
	return false
}

// ConfigValue is key as the source's config holds it, whatever environment variable or default
// stands in for it in the merged settings; false when the config does not hold the key. A
// snapshot of a source that could not tell its config apart gives the merged value.
func (s *ReaderSnapshot) ConfigValue(key string) (any, bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	if !s.layered {
		if !s.reader.InConfig(key) {
			return nil, false
		}
		return s.reader.Get(key), true
	}
	value, ok := s.config[key]
	return value, ok
}

// withConfigLayerOf gives s the config layer of base for every key outside the sections named,
// and keeps its own for those: the snapshot of a reader that was assembled from base's settings,
// which holds them all as one layer, with the sections read anew from a config file.
func (s *ReaderSnapshot) withConfigLayerOf(base *ReaderSnapshot, fresh map[string]any, sections ...string) *ReaderSnapshot {
	if s == nil || base == nil || !base.layered {
		return s
	}
	reread := func(key string) bool {
		for _, section := range sections {
			if key == section || strings.HasPrefix(key, section+".") {
				return true
			}
		}
		return false
	}
	layer := map[string]any{}
	for key, value := range base.config {
		if !reread(key) {
			layer[key] = value
		}
	}
	for key, value := range fresh {
		if reread(key) {
			layer[key] = value
		}
	}
	s.config, s.layered = layer, true
	return s
}

func (s *ReaderSnapshot) UnmarshalKey(key string, rawVal any, opts ...viper.DecoderConfigOption) error {
	return s.reader.UnmarshalKey(key, rawVal, opts...)
}

func (s *ReaderSnapshot) AllSettings() map[string]any {
	return s.reader.AllSettings()
}

func (s *ReaderSnapshot) ConfigFileUsed() string {
	return s.configFile
}
