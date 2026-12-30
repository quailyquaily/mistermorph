//go:build morph_services

package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Private stdin interface for the C Console. The channel service owns
// provider credentials, recipient validation and the Agent Link protocol.
func init() {
	channelCommand = &cobra.Command{
		Use: "channel-tool NAME", Hidden: true, Args: cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if name != toolsutil.BuiltinAgentSend && name != toolsutil.BuiltinContactsSend {
				return fmt.Errorf("unsupported channel tool")
			}
			var in struct {
				Workspace string
				Params    map[string]any
			}
			if err := json.NewDecoder(io.LimitReader(cmd.InOrStdin(), 4<<20)).Decode(&in); err != nil {
				return err
			}
			cfg, err := toolsutil.StaticRegistryConfigFromReader(viper.GetViper())
			if err != nil {
				return err
			}
			cfg.Common.PathRoots.WorkspaceDir = in.Workspace
			reg := tools.NewRegistry()
			toolsutil.RegisterStaticTools(reg, cfg, map[string]bool{name: true}, map[string]bool{toolsutil.SearchableContactsSendTrigger: true})
			tool, ok := reg.Get(name)
			if !ok {
				return fmt.Errorf("channel tool unavailable")
			}
			out, err := tool.Execute(cmd.Context(), in.Params)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), out)
			return err
		},
	}
}
