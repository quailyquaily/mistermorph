package channelopts

import (
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/pluginchannel"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/spf13/viper"
)

type PluginChannelConfig struct {
	DefaultAddressingConfidenceThreshold float64
	DefaultAddressingInterjectThreshold  float64
	GlobalTaskTimeout                    time.Duration
	MaxConcurrency                       int
	FileCacheDir                         string
	ServerAuthToken                      string
	ServerMaxQueue                       int
	ServerRelay                          daemonruntime.RelayOptions
	BusMaxInFlight                       int
	RequestTimeout                       time.Duration
	AgentLimits                          agent.Limits
	EngineToolsConfig                    agent.EngineToolsConfig
}

func PluginChannelConfigFromReader(r ConfigReader) PluginChannelConfig {
	if r == nil {
		return PluginChannelConfig{}
	}
	return PluginChannelConfig{
		DefaultAddressingConfidenceThreshold: configdefaults.DefaultAddressingThreshold,
		DefaultAddressingInterjectThreshold:  configdefaults.DefaultAddressingThreshold,
		GlobalTaskTimeout:                    r.GetDuration("timeout"),
		MaxConcurrency:                       configdefaults.DefaultChannelMaxConcurrency,
		FileCacheDir:                         strings.TrimSpace(r.GetString("file_cache_dir")),
		ServerAuthToken:                      strings.TrimSpace(r.GetString("server.auth_token")),
		ServerMaxQueue:                       r.GetInt("server.max_queue"),
		ServerRelay:                          RelayOptionsFromReader(r),
		BusMaxInFlight:                       r.GetInt("bus.max_inflight"),
		RequestTimeout:                       r.GetDuration("llm.request_timeout"),
		AgentLimits:                          agentLimitsFromReader(r),
		EngineToolsConfig:                    engineToolsConfigFromReader(r),
	}
}

func PluginChannelConfigFromViper() PluginChannelConfig {
	return PluginChannelConfigFromReader(viper.GetViper())
}

// ApplyGroupTriggerSettings reads host settings only for built-ins that share the
// group trigger controls. A configured zero is a valid slider position.
func ApplyGroupTriggerSettings(o *pluginchannel.RunOptions, r ConfigReader) {
	p := o.Plugin
	if p == nil || !p.Builtin || p.Channel == nil || r == nil {
		return
	}
	id := p.Channel.ID
	switch id {
	case "telegram", "slack", "discord", "lark", "line":
	default:
		return
	}
	o.RecordUntriggered = r.GetBool(id + ".record_untriggered")
	if key := id + ".addressing_confidence_threshold"; r.Get(key) != nil {
		o.AddressingConfidenceThreshold = r.GetFloat64(key)
	}
	if key := id + ".addressing_interject_threshold"; r.Get(key) != nil {
		o.AddressingInterjectThreshold = r.GetFloat64(key)
	}
	o.AddressingThresholdsSet = true
}
