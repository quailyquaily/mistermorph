package relaycmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/logutil"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const (
	DefaultListen = "127.0.0.1:9090"
	RelayTokenEnv = "MISTER_MORPH_RELAY_TOKEN"
)

// New returns the `morph relay` command tree.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "relay",
		Short: "Stateless relay tunnel server for remote Morph endpoints",
	}
	cmd.AddCommand(newServeCmd())
	return cmd
}

func newServeCmd() *cobra.Command {
	var listenFlag string
	var tokenFlag string

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start a relay server that tunnels /e/<endpoint_id>/runtime/* to connected Morph runtimes",
		RunE: func(cmd *cobra.Command, _ []string) error {
			logger, err := logutil.LoggerFromViper()
			if err != nil {
				logger = slog.Default()
			}
			listen := strings.TrimSpace(listenFlag)
			if listen == "" {
				listen = strings.TrimSpace(viper.GetString("relay.listen"))
			}
			if listen == "" {
				listen = DefaultListen
			}

			token := strings.TrimSpace(tokenFlag)
			if token == "" {
				token = strings.TrimSpace(os.Getenv(RelayTokenEnv))
			}
			if token == "" {
				token = strings.TrimSpace(viper.GetString("relay.token"))
			}
			if token == "" {
				return fmt.Errorf("relay token is required: pass --token, set %s, or configure relay.token", RelayTokenEnv)
			}

			return Serve(cmd.Context(), ServeOptions{
				Listen: listen,
				Token:  token,
				Logger: logger,
			})
		},
	}

	cmd.Flags().StringVar(&listenFlag, "listen", "", fmt.Sprintf("Listen address (default %q or relay.listen).", DefaultListen))
	cmd.Flags().StringVar(&tokenFlag, "token", "", fmt.Sprintf("Shared registration token for connecting runtimes (prefer %s).", RelayTokenEnv))
	return cmd
}

// ServeOptions configures a running relay HTTP server.
type ServeOptions struct {
	Listen string
	Token  string
	Logger *slog.Logger
	// OnReady, when set, receives the bound listener address once accepting connections (for tests).
	OnReady func(addr string)
}

// Serve runs the stateless relay server until ctx is canceled.
func Serve(ctx context.Context, opts ServeOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	relayServer, err := relaytunnel.NewServer(relaytunnel.ServerOptions{
		Token:  opts.Token,
		Logger: logger,
	})
	if err != nil {
		return err
	}
	defer func() { _ = relayServer.Close() }()

	listen := strings.TrimSpace(opts.Listen)
	if listen == "" {
		listen = DefaultListen
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	boundAddr := ln.Addr().String()
	httpServer := relaytunnel.NewHTTPServer(boundAddr, relayServer.Handler())

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpServer.Serve(ln)
	}()

	logger.Info("relay_server_start", "addr", boundAddr)
	if opts.OnReady != nil {
		opts.OnReady(boundAddr)
	}

	select {
	case <-ctx.Done():
		_ = relayServer.Close()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		if serveErr := <-errCh; serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
		return nil
	case serveErr := <-errCh:
		if errors.Is(serveErr, http.ErrServerClosed) {
			return nil
		}
		return serveErr
	}
}
