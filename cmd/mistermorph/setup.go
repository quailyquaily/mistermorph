package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/configcmd"
	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/configrevision"
	"github.com/quailyquaily/mistermorph/internal/configsettings"
	"github.com/quailyquaily/mistermorph/internal/configstore"
	"github.com/quailyquaily/mistermorph/internal/consoleuser"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

func newSetupCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "setup",
		Short:        "Configure your name, model, voice and agent persona interactively",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !supportsInteractivePrompts(cmd) {
				return errors.New("morph setup needs an interactive terminal; use morph config for scripts")
			}
			store := secref.NewOSStore()
			w := &setupWizard{
				ctx: cmd.Context(),
				in:  bufio.NewReader(cmd.InOrStdin()),
				out: cmd.OutOrStdout(),
				tty: cmd.InOrStdin().(*os.File),
				dir: statepaths.FileStateDir(),
				owner: agentsettings.NewFileOwner(agentsettings.FileOwnerOptions{
					ConfigPath:         configcmd.ConfigPath(),
					Reader:             viper.GetViper(),
					OSStore:            store,
					RequireSecretStore: store != nil,
				}),
			}
			if store == nil {
				fmt.Fprintln(w.out, "System secret storage is disabled. New keys will be saved in the configuration.")
			}
			return w.run()
		},
	}
}

type setupWizard struct {
	ctx           context.Context
	in            *bufio.Reader
	out           io.Writer
	tty           *os.File
	owner         *agentsettings.FileOwner
	dir           string
	name, persona string
}

var errSetupBack = errors.New("previous step")
var errSetupQuit = errors.New("stop setup")

func (w *setupWizard) run() error {
	fmt.Fprintf(w.out, "Morph setup · %s\nEnter keeps a default. Each completed step is saved. Type :back or :quit at a prompt.\n", w.owner.ConfigPath())
	steps := []struct {
		label string
		run   func() error
	}{
		{"Your name", w.user},
		{"Appearance", func() error {
			fmt.Fprintln(w.out, "The terminal controls its theme and font size. Console appearance is set on each device.")
			return nil
		}},
		{"Language model", w.model},
		{"Voice", w.voice},
		{"Agent persona", w.identity},
	}
	overview := false
	for i := 0; ; {
		var err error
		if i == len(steps) {
			view, e := w.owner.View(w.ctx)
			if e != nil {
				return e
			}
			fmt.Fprintf(w.out, "\nSetup overview\n  1. User     %s\n  2. Display  terminal settings\n  3. Model    %s · %s\n  4. Voice    transcription %s · speech %s\n  5. Persona  %s\n", w.name, view.LLM.InferenceProvider, view.LLM.Model, voiceRoute(view, "transcription"), voiceRoute(view, "speech"), w.persona)
			var answer string
			answer, err = w.ask("Edit a step (1–5) or finish", "done", false)
			if err == nil {
				if answer == "done" {
					fmt.Fprintln(w.out, "Setup complete. Run morph chat to start.")
					return nil
				}
				n, e := strconv.Atoi(answer)
				if e != nil || n < 1 || n > len(steps) {
					continue
				}
				i = n - 1
				overview = true
				continue
			}
		} else {
			fmt.Fprintf(w.out, "\n[%d/%d] %s\n", i+1, len(steps), steps[i].label)
			err = steps[i].run()
		}
		switch {
		case errors.Is(err, errSetupQuit):
			return nil
		case errors.Is(err, errSetupBack):
			if overview {
				i = len(steps)
				overview = false
			} else {
				i = max(0, i-1)
				if i == 1 {
					i = 0
				}
			}
		case err != nil:
			return err
		case overview:
			i = len(steps)
			overview = false
		default:
			i++
		}
	}
}

func (w *setupWizard) ask(label, def string, secret bool) (string, error) {
	if err := w.ctx.Err(); err != nil {
		return "", err
	}
	fmt.Fprint(w.out, label)
	if def != "" && !secret {
		fmt.Fprintf(w.out, " [%s]", strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, def))
	}
	fmt.Fprint(w.out, "> ")
	var raw string
	var err error
	if secret && w.tty != nil {
		if w.in.Buffered() > 0 {
			return "", errors.New("please enter credentials one prompt at a time")
		}
		var data []byte
		data, err = term.ReadPassword(int(w.tty.Fd()))
		fmt.Fprintln(w.out)
		raw = string(data)
		clear(data)
	} else {
		raw, err = w.in.ReadString('\n')
	}
	if err != nil {
		return "", err
	}
	if err := w.ctx.Err(); err != nil {
		return "", err
	}
	answer := strings.TrimSpace(raw)
	switch answer {
	case ":back":
		return "", errSetupBack
	case ":quit":
		return "", errSetupQuit
	case "":
		return def, nil
	}
	if strings.IndexFunc(answer, unicode.IsControl) >= 0 {
		return "", errors.New("control characters are not allowed")
	}
	return answer, nil
}

func (w *setupWizard) choose(label string, options []string, def string) (string, error) {
	for i, opt := range options {
		fmt.Fprintf(w.out, "  %d. %s\n", i+1, opt)
	}
	for {
		v, err := w.ask(label, def, false)
		if err != nil {
			return "", err
		}
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= len(options) {
			return options[n-1], nil
		}
		for _, opt := range options {
			if strings.EqualFold(v, opt) {
				return opt, nil
			}
		}
		fmt.Fprintln(w.out, "Choose a listed number or name.")
	}
}

func (w *setupWizard) user() error {
	path := w.owner.ConfigPath()
	saved, err := configrevision.Read(path)
	if err != nil {
		return err
	}
	fields := configsettings.ConsoleFields()
	view, err := configsettings.View(saved.Data, fields)
	if err != nil {
		return err
	}
	const key = consoleuser.ConfigKey
	current, _ := view.Values[key].(string)
	w.name = current
	if state := view.FieldStates[key]; !state.Editable || state.EnvName != "" {
		fmt.Fprintln(w.out, "Managed by", state.EnvName)
		return nil
	}
	for {
		value, err := w.ask("What should Morph call you?", current, false)
		if err != nil {
			return err
		}
		name, err := consoleuser.NormalizeName(value)
		if err != nil {
			fmt.Fprintln(w.out, err)
			continue
		}
		w.name = name
		if name == current {
			return nil
		}
		encoded, _ := json.Marshal(name)
		data, err := configsettings.Apply(saved.Data, configsettings.Update{Changes: map[string]json.RawMessage{key: encoded}}, fields)
		if err != nil {
			return err
		}
		latest, err := configrevision.Read(path)
		if err != nil {
			return err
		}
		if latest.Revision != saved.Revision {
			return errors.New("configuration changed during setup; run morph setup again")
		}
		return configstore.WriteFileBy(path, data, configstore.ByCLI)
	}
}

func (w *setupWizard) save(view agentsettings.AgentSettingsView, update agentsettings.AgentSettingsUpdate) error {
	update.ConfigRevision = view.ConfigRevision
	if _, err := w.owner.Update(w.ctx, update); err != nil {
		return err
	}
	reader, err := w.owner.LoadCandidate()
	if err != nil {
		return err
	}
	w.owner.ReplaceReader(reader)
	return nil
}
