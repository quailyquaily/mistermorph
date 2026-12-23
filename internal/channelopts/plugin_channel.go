package channelopts

import (
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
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
