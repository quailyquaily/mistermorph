package shellenv

import (
	"context"
	"sort"
)

type extraEnvKey struct{}

// WithExtraEnv adds variables to the environment of the commands the shell tools start under
// ctx, on top of what an outer context already added.
func WithExtraEnv(ctx context.Context, env map[string]string) context.Context {
	if len(env) == 0 {
		return ctx
	}
	merged := map[string]string{}
	for k, v := range ExtraEnv(ctx) {
		merged[k] = v
	}
	for k, v := range env {
		if name := NormalizeName(k); name != "" {
			merged[name] = v
		}
	}
	return context.WithValue(ctx, extraEnvKey{}, merged)
}

// ExtraEnv is what WithExtraEnv added to ctx.
func ExtraEnv(ctx context.Context) map[string]string {
	if ctx == nil {
		return nil
	}
	env, _ := ctx.Value(extraEnvKey{}).(map[string]string)
	return env
}

// AppendExtraEnv returns env with ctx's extra variables, which replace same-named ones.
func AppendExtraEnv(ctx context.Context, env []string) []string {
	extra := ExtraEnv(ctx)
	if len(extra) == 0 {
		return env
	}
	out := make([]string, 0, len(env)+len(extra))
	for _, kv := range env {
		name := kv
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				name = kv[:i]
				break
			}
		}
		if _, replaced := extra[name]; !replaced {
			out = append(out, kv)
		}
	}
	names := make([]string, 0, len(extra))
	for name := range extra {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out = append(out, name+"="+extra[name])
	}
	return out
}
