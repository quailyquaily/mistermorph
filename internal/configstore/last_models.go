package configstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// The model last set for each inference provider, kept per agent (one record per provider, shared
// by the default model and every profile): when someone comes back to a provider, the Console
// fills in the model they used with it. Beside it, the API base last set for the provider, filled in
// the same way. Recorded as the config is saved; never part of the config. No secret is recorded.

// providerPlace is what one place of a config (the default model or a profile) says: its inference
// provider, its model and its API base (endpoint).
type providerPlace struct {
	// place names it: "" for the default model, "profile:" and its name for a profile.
	place                     string
	provider, model, endpoint string
}

// providerPlaces is what a config says, for the default model and each profile in that order. A
// place without a provider is left out.
func providerPlaces(r Rows) []providerPlace {
	var out []providerPlace
	add := func(place, provider, model, endpoint string) {
		provider = strings.ToLower(strings.TrimSpace(provider))
		if provider != "" {
			out = append(out, providerPlace{place, provider, strings.TrimSpace(model), strings.TrimSpace(endpoint)})
		}
	}
	settings := map[string]string{}
	for _, s := range r.Settings {
		settings[s.Path] = settingText(s.Value)
	}
	add("", firstText(settings["llm.inference_provider"], settings["llm.provider"]), settings["llm.model"], settings["llm.endpoint"])
	for _, p := range r.Profiles {
		add("profile:"+p.Name, firstText(itemText(p, "inference_provider"), itemText(p, "provider")), itemText(p, "model"), itemText(p, "endpoint"))
	}
	return out
}

// providerModels is, for each place with both a provider and a model, the pair.
func providerModels(r Rows) [][2]string {
	var out [][2]string
	for _, p := range providerPlaces(r) {
		if p.model != "" {
			out = append(out, [2]string{p.provider, p.model})
		}
	}
	return out
}

// providerAPIBases is, for each place with both a provider and an API base, the pair. A provider
// that takes no API base of its own has none in its place, so it has nothing here.
func providerAPIBases(r Rows) [][2]string {
	var out [][2]string
	for _, p := range providerPlaces(r) {
		if p.endpoint != "" {
			out = append(out, [2]string{p.provider, p.endpoint})
		}
	}
	return out
}

// settingText is a settings row's value (JSON) as text: a string's own text, "" for anything else.
func settingText(value string) string {
	var text string
	if err := json.Unmarshal([]byte(value), &text); err != nil {
		return ""
	}
	return text
}

func firstText(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func itemText(item itemRow, col string) string {
	text, _ := item.Cols[col].(string)
	return text
}

// recordProviderModels keeps, for each provider whose model this save set or changed, that model,
// and likewise its API base. A pair the config already had is not a new choice, so it does not
// replace a later one made in another place for the same provider; a provider with no record yet
// takes what the config has. A provider without a recorded model gets no API base: the record is
// one row per provider, and its model is what makes the row. An API base removed from a place that
// keeps its provider is removed from the record.
func recordProviderModels(ctx context.Context, q queryer, before, after Rows, now string) error {
	had := map[[2]string]bool{}
	for _, pair := range providerModels(before) {
		had[pair] = true
	}
	for _, pair := range providerModels(after) {
		var err error
		if had[pair] {
			_, err = q.ExecContext(ctx, `INSERT INTO llm_provider_models (inference_provider, model, updated_at) VALUES (?, ?, ?)
				ON CONFLICT (inference_provider) DO NOTHING`, pair[0], pair[1], now)
		} else {
			_, err = q.ExecContext(ctx, `INSERT INTO llm_provider_models (inference_provider, model, updated_at) VALUES (?, ?, ?)
				ON CONFLICT (inference_provider) DO UPDATE SET model = excluded.model, updated_at = excluded.updated_at`,
				pair[0], pair[1], now)
		}
		if err != nil {
			return fmt.Errorf("record the model of %s: %w", pair[0], err)
		}
	}
	hadBase := map[[2]string]bool{}
	for _, pair := range providerAPIBases(before) {
		hadBase[pair] = true
	}
	// A place that stays with its provider and gives up its API base takes the record with it,
	// while the record is still that base: coming back to the provider later does not bring back a
	// base someone removed.
	basesBefore := map[string]providerPlace{}
	for _, p := range providerPlaces(before) {
		basesBefore[p.place] = p
	}
	for _, p := range providerPlaces(after) {
		was, ok := basesBefore[p.place]
		if !ok || was.provider != p.provider || was.endpoint == "" || p.endpoint != "" {
			continue
		}
		if _, err := q.ExecContext(ctx, `UPDATE llm_provider_models SET api_base = NULL, updated_at = ? WHERE inference_provider = ? AND api_base = ?`,
			now, p.provider, was.endpoint); err != nil {
			return fmt.Errorf("drop the API base of %s: %w", p.provider, err)
		}
	}
	// A place that left its provider, or never had an API base, keeps what was recorded: it sets nothing.
	for _, pair := range providerAPIBases(after) {
		var err error
		if hadBase[pair] {
			_, err = q.ExecContext(ctx, `UPDATE llm_provider_models SET api_base = ? WHERE inference_provider = ? AND api_base IS NULL`,
				pair[1], pair[0])
		} else {
			_, err = q.ExecContext(ctx, `UPDATE llm_provider_models SET api_base = ?, updated_at = ? WHERE inference_provider = ?`,
				pair[1], now, pair[0])
		}
		if err != nil {
			return fmt.Errorf("record the API base of %s: %w", pair[0], err)
		}
	}
	return nil
}

// LastModels is the model last set for each inference provider in the agent.db beside path (the
// config's path), by provider, and the API base last set for each provider that has one. A config
// kept in a file has no record: empty maps.
func LastModels(ctx context.Context, path string) (models map[string]string, apiBases map[string]string, err error) {
	models, apiBases = map[string]string{}, map[string]string{}
	if !IsDBConfigPath(path) {
		return models, apiBases, nil
	}
	db, err := dbFor(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT inference_provider, model, api_base FROM llm_provider_models`)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var provider, model string
		var apiBase sql.NullString
		if err := rows.Scan(&provider, &model, &apiBase); err != nil {
			return nil, nil, err
		}
		models[provider] = model
		if base := strings.TrimSpace(apiBase.String); base != "" {
			apiBases[provider] = base
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return models, apiBases, nil
}
