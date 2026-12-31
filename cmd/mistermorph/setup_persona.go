package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/personastore"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

func (w *setupWizard) identity() error {
	store, err := personastore.Open(w.ctx, w.dir)
	if err != nil {
		return err
	}
	defer store.Close()
	current, exists, err := store.Identity(w.ctx)
	if err != nil {
		return err
	}
	defaults := current
	if !exists {
		body, err := loadIdentityTemplate()
		if err != nil {
			return err
		}
		defaults, err = personastore.ParseIdentityYAML(body)
		if err != nil {
			return err
		}
	}
	var patch personastore.IdentityPatch
	name, err := w.required("Agent name", defaults.Name, false)
	if err != nil {
		return err
	}
	if name != current.Name {
		patch.Name = &name
	}
	for _, field := range []struct {
		label, def, old string
		dst             **string
	}{
		{"Creature", defaults.Creature, current.Creature, &patch.Creature}, {"Vibe", defaults.Vibe, current.Vibe, &patch.Vibe}, {"Emoji", defaults.Emoji, current.Emoji, &patch.Emoji},
	} {
		v, err := w.ask(field.label, field.def, false)
		if err != nil {
			return err
		}
		if v != field.old {
			*field.dst = &v
		}
	}
	image, err := w.ask("Avatar WebP path (Enter keeps current image)", "", false)
	if err != nil {
		return err
	}
	var avatar []byte
	if image != "" {
		file, err := os.Open(pathutil.ExpandHomePath(image))
		if err != nil {
			return err
		}
		defer file.Close()
		const maxBytes = 2 << 20
		avatar, err = io.ReadAll(io.LimitReader(file, maxBytes+1))
		if err != nil {
			return err
		}
		if len(avatar) > maxBytes || http.DetectContentType(avatar) != "image/webp" {
			return errors.New("avatar must be a WebP image up to 2 MiB")
		}
	}
	soul, err := w.soul(current.Soul)
	if err != nil {
		return err
	}
	if soul != current.Soul {
		patch.Soul = &soul
	}
	if patch != (personastore.IdentityPatch{}) {
		if _, err := store.PatchIdentity(w.ctx, patch, personastore.ByCLI); err != nil {
			return err
		}
	}
	w.persona = name
	if avatar != nil {
		return fsstore.WriteBytesAtomic(filepath.Join(w.dir, statepaths.PersonaDirName, statepaths.ProfileImageFilename), avatar, fsstore.FileOptions{})
	}
	return nil
}

func (w *setupWizard) soul(current string) (string, error) {
	options, err := loadInstallSoulPresetOptions()
	if err != nil {
		return "", err
	}
	var choices []string
	if strings.TrimSpace(current) != "" {
		choices = append(choices, "keep")
	}
	for _, opt := range options {
		choices = append(choices, opt.Title)
	}
	choice, err := w.choose("Soul", choices, choices[0])
	if err != nil || choice == "keep" {
		return current, err
	}
	id, ok := matchInstallSoulPresetChoice(options, choice)
	if !ok {
		return "", fmt.Errorf("unknown soul %q", choice)
	}
	if id != "custom" {
		raw, err := loadEmbeddedSoulTemplateByID(id)
		return personastore.ParseSoul(raw), err
	}
	dir, err := os.MkdirTemp("", "morph-setup-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "soul.md")
	if err := os.WriteFile(path, []byte(current), 0600); err != nil {
		return "", err
	}
	if err := installSystemEditorOpener(path); err != nil {
		return "", err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	soul := personastore.ParseSoul(string(raw))
	if soul == "" {
		return "", errors.New("custom soul must not be empty")
	}
	return soul, nil
}
