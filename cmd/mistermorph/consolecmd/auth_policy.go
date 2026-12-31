package consolecmd

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/configstore"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"go.yaml.in/yaml/v3"
)

// authConfigUnavailableCode is the code of a login refused because the saved password cannot be read.
const authConfigUnavailableCode = "config_unavailable"

// consoleAuthPolicy is what the console goes by for its login: a password, none (the console is
// open), or unknown, which keeps it locked.
type consoleAuthPolicy struct {
	password     string
	passwordHash string
	// unavailable says why the saved password could not be read. While it is set the console takes
	// no password login and is not open either; sessions that already exist keep working.
	unavailable string
}

// resolveConsoleAuthPolicy settles the console's login from the loaded config, and where that has
// no password, from the saved config itself. The loaded config has none both when none is saved and
// when the config did not load (repair mode, on defaults only) or a reference in the password
// resolved to nothing; only the first of these means an open console. So the saved config is read
// again for the two password keys alone: other settings that do not resolve do not matter here.
// A nil source is the process's own (the environment, the OS secret store, AWS Secrets Manager).
func resolveConsoleAuthPolicy(ctx context.Context, configPath, loadedPassword, loadedHash string, source secref.Source) consoleAuthPolicy {
	if consolePasswordConfigured(loadedPassword, loadedHash) {
		return consoleAuthPolicy{password: loadedPassword, passwordHash: loadedHash}
	}
	raw, err := configstore.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Nothing is saved yet: a first run.
			return consoleAuthPolicy{}
		}
		return consoleAuthPolicy{unavailable: fmt.Sprintf("the saved config cannot be read: %v", err)}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return consoleAuthPolicy{unavailable: fmt.Sprintf("the saved config cannot be parsed: %v", err)}
	}
	saved := map[string]string{}
	for _, key := range []string{"console.password", "console.password_hash"} {
		value, _ := yamlScalarAtPath(raw, key)
		saved[key] = strings.TrimSpace(value)
	}
	if !consolePasswordConfigured(saved["console.password"], saved["console.password_hash"]) {
		// The saved config has no password: the console is open, as configured.
		return consoleAuthPolicy{}
	}
	if source == nil {
		source = configutil.DefaultSecretRefSource()
	}
	resolver := secref.NewResolver(source)
	policy := consoleAuthPolicy{}
	for _, key := range []string{"console.password", "console.password_hash"} {
		if saved[key] == "" {
			continue
		}
		result, err := resolver.ResolveString(ctx, saved[key], secref.Options{})
		switch {
		case err != nil:
			return consoleAuthPolicy{unavailable: fmt.Sprintf("%s cannot be read: %v", key, err)}
		case len(result.MissingEnv) > 0:
			return consoleAuthPolicy{unavailable: fmt.Sprintf("%s names an environment variable that is not set: %s", key, strings.Join(result.MissingEnv, ", "))}
		case len(result.Warnings) > 0:
			return consoleAuthPolicy{unavailable: fmt.Sprintf("%s cannot be read: %s", key, result.Warnings[0].String())}
		case strings.TrimSpace(result.Value) == "":
			return consoleAuthPolicy{unavailable: key + " resolves to nothing"}
		}
		if key == "console.password" {
			policy.password = result.Value
		} else {
			policy.passwordHash = result.Value
		}
	}
	return policy
}
