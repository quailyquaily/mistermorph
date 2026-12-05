// release-update-sign makes the key that signs update manifests, signs a
// manifest and verifies one:
//
//	go run ./scripts/release-update-sign keygen -secret-out update-signing.key
//	go run ./scripts/release-update-sign sign -file update.json
//	go run ./scripts/release-update-sign verify -file update.json
//
// keygen prints the public key (the line for desktop/nsh/update-signing.pub)
// and writes the secret (the UPDATE_SIGNING_KEY secret's value) to a file
// only its owner can read. sign reads the secret from UPDATE_SIGNING_KEY and
// writes <file>.sig. verify checks <file>.sig against the public key file.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/updatesign"
)

const defaultPublicKeyPath = "desktop/nsh/update-signing.pub"

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Getenv); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "release-update-sign: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		return errors.New("missing command (keygen, sign or verify)")
	}
	switch args[0] {
	case "keygen":
		return keygen(args[1:], out)
	case "sign":
		return sign(args[1:], out, getenv)
	case "verify":
		return verify(args[1:], out)
	}
	return fmt.Errorf("unknown command %q (want keygen, sign or verify)", args[0])
}

func keygen(args []string, out io.Writer) error {
	var secretOut string
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	fs.StringVar(&secretOut, "secret-out", "", "File to write the secret seed to (must not exist)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(secretOut) == "" {
		return errors.New("missing -secret-out")
	}
	seed, public, err := updatesign.GenerateSeed()
	if err != nil {
		return fmt.Errorf("generate key: %w", err)
	}
	// Never over a file that is there: it may be the key in use.
	file, err := os.OpenFile(secretOut, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("write secret: %w", err)
	}
	if _, err := file.WriteString(seed + "\n"); err != nil {
		_ = file.Close()
		return fmt.Errorf("write secret: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("write secret: %w", err)
	}
	_, _ = fmt.Fprintf(out, "%s\n", updatesign.EncodePublicKey(public))
	return nil
}

func sign(args []string, out io.Writer, getenv func(string) string) error {
	var path string
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	fs.StringVar(&path, "file", "", "The update manifest to sign")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(path) == "" {
		return errors.New("missing -file")
	}
	secret := getenv(updatesign.KeyEnv)
	if strings.TrimSpace(secret) == "" {
		return fmt.Errorf("%s is not set", updatesign.KeyEnv)
	}
	key, err := updatesign.ParseSeed(secret)
	if err != nil {
		return err
	}
	manifest, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	sigPath := path + updatesign.SignatureSuffix
	if err := os.WriteFile(sigPath, updatesign.Sign(key, manifest), 0o644); err != nil {
		return fmt.Errorf("write signature: %w", err)
	}
	_, _ = fmt.Fprintf(out, "signed %s: %s\n", path, sigPath)
	return nil
}

func verify(args []string, out io.Writer) error {
	var path, sigPath, publicKeyPath string
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.StringVar(&path, "file", "", "The update manifest to check")
	fs.StringVar(&sigPath, "signature", "", "Its signature file (default <file>.sig)")
	fs.StringVar(&publicKeyPath, "public-key", defaultPublicKeyPath, "The public key file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(path) == "" {
		return errors.New("missing -file")
	}
	if strings.TrimSpace(sigPath) == "" {
		sigPath = path + updatesign.SignatureSuffix
	}
	publicText, err := os.ReadFile(publicKeyPath)
	if err != nil {
		return fmt.Errorf("read public key: %w", err)
	}
	public, err := updatesign.ParsePublicKey(string(publicText))
	if err != nil {
		return err
	}
	manifest, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	signature, err := os.ReadFile(sigPath)
	if err != nil {
		return fmt.Errorf("read signature: %w", err)
	}
	if err := updatesign.Verify(public, manifest, signature); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "%s: the signature verifies against %s\n", path, publicKeyPath)
	return nil
}
