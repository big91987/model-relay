package relay

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Upstream struct {
	ID                   int64        `json:"id"`
	Name                 string       `json:"name"`
	URL                  string       `json:"url"`
	Enabled              bool         `json:"enabled"`
	Revision             int64        `json:"revision"`
	ExecutionRevision    int64        `json:"execution_revision"`
	CredentialConfigured bool         `json:"credential_configured"`
	Check                *CheckResult `json:"check"`
	Encrypted            []byte       `json:"-"`
	SourceKind           string       `json:"source_kind,omitempty"`
	// Provider is the video generation protocol this upstream speaks
	// (minimax|seedance). It defaults to minimax for legacy rows so an
	// upgraded installation keeps its existing MiniMax routes (AC-1.1).
	Provider string `json:"provider"`
}

type CheckResult struct {
	ID                int64   `json:"id"`
	ExecutionRevision int64   `json:"execution_revision"`
	State             string  `json:"state"`
	Started           string  `json:"started_at"`
	Finished          *string `json:"finished_at"`
	Duration          *int64  `json:"duration_ms"`
	Code              string  `json:"error_code"`
	Status            *int    `json:"upstream_status"`
	Applicable        bool    `json:"applicable"`
}

func pageLimit(request *http.Request) (int, bool) {
	limit := 50
	if value := request.URL.Query().Get("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 100 {
			return 0, false
		}
		limit = parsed
	}
	return limit, true
}

func configChanged(transaction *sql.Tx) error {
	_, err := transaction.Exec("UPDATE meta SET config_revision=config_revision+1")
	return err
}

func configurationConflict(writer http.ResponseWriter, revision int64) {
	reply(writer, 409, map[string]any{"error": map[string]string{"type": "relay_error", "code": "configuration_conflict", "message": "Configuration changed; reload before editing"}, "current_revision": revision})
}

func (server *Server) upstreams(writer http.ResponseWriter, request *http.Request) {
	path := strings.TrimPrefix(request.URL.Path, "/admin/api/upstreams")
	if path == "" && request.Method == http.MethodGet {
		limit, ok := pageLimit(request)
		cursor := int64(0)
		if raw := request.URL.Query().Get("cursor"); raw != "" {
			var err error
			cursor, err = strconv.ParseInt(raw, 10, 64)
			ok = ok && err == nil && cursor > 0
		}
		if !ok {
			failure(writer, 400, "invalid_cursor", "")
			return
		}
		server.mu.RLock()
		defer server.mu.RUnlock()
		rows, err := server.Store.DB.Query("SELECT id FROM upstream WHERE id>? ORDER BY id LIMIT ?", cursor, limit+1)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		ids := []int64{}
		for rows.Next() {
			var id int64
			if rows.Scan(&id) != nil {
				rows.Close()
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		var next any
		if len(ids) > limit {
			ids = ids[:limit]
			next = strconv.FormatInt(ids[len(ids)-1], 10)
		}
		list := []Upstream{}
		for _, id := range ids {
			value, err := server.Store.upstreamByID(id)
			if err != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			list = append(list, value)
		}
		reply(writer, 200, map[string]any{"data": list, "next_cursor": next})
		return
	}
	id := int64(0)
	suffix := ""
	if path != "" {
		// Known action suffixes are peeled off before the ID is parsed, so the
		// numeric parse of unknown suffixes keeps returning 404 and
		// /import-models can never be swallowed by the shorter /models match.
		for _, known := range []string{"check", "models", "import-models"} {
			if strings.HasSuffix(path, "/"+known) {
				suffix = known
				break
			}
		}
		raw := strings.TrimPrefix(path, "/")
		if suffix != "" {
			raw = strings.TrimSuffix(strings.TrimSuffix(raw, suffix), "/")
		}
		var err error
		id, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			failure(writer, 404, "not_found", "")
			return
		}
	}
	switch suffix {
	case "check":
		server.checkUpstream(writer, request, id)
		return
	case "models":
		server.upstreamModels(writer, request, id)
		return
	case "import-models":
		server.importUpstreamModels(writer, request, id)
		return
	}
	if request.Method == http.MethodGet && id > 0 {
		server.mu.RLock()
		defer server.mu.RUnlock()
		value, err := server.Store.upstreamByID(id)
		if err == sql.ErrNoRows {
			failure(writer, 404, "not_found", "")
		} else if err != nil {
			failure(writer, 503, "storage_unavailable", "")
		} else {
			reply(writer, 200, value)
		}
		return
	}
	creating := path == "" && request.Method == http.MethodPost
	if !creating && !(id > 0 && request.Method == http.MethodPatch) {
		failure(writer, 405, "method_not_allowed", "")
		return
	}
	var input struct {
		Name       string `json:"name"`
		URL        string `json:"url"`
		Token      string `json:"token"`
		Enabled    *bool  `json:"enabled"`
		Expected   *int64 `json:"expected_revision"`
		SourceKind string `json:"source_kind"`
		Provider   string `json:"provider"`
	}
	if jsonInput(writer, request, &input) != nil || input.Enabled == nil || !validName(strings.TrimSpace(input.Name)) || len(input.Token) > 8192 || strings.ContainsAny(input.Token, "\r\n\x00") || !creating && input.Expected == nil {
		failure(writer, 400, "invalid_request", "")
		return
	}
	if input.SourceKind != "" && input.SourceKind != "provider" && input.SourceKind != "self_hosted" && input.SourceKind != "unspecified" {
		failure(writer, 400, "invalid_source_kind", "")
		return
	}
	// A declared provider is explicit configuration, never silently dropped:
	// before the provider-ownership schema only the MiniMax default is
	// representable, so seedance asks for the explicit storage upgrade
	// (AC-9.1).
	if input.Provider != "" && !validVideoProvider(input.Provider) {
		failure(writer, 400, "invalid_video_provider", "")
		return
	}
	if input.Provider == videoProviderSeedance && server.Store.Schema < videoProviderSchemaLevel {
		failure(writer, 410, "storage_schema_required", "")
		return
	}
	normalized, err := server.Config.Policy.URL(request.Context(), input.URL)
	if err != nil {
		failure(writer, 400, "invalid_destination", "")
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	var current Upstream
	if !creating {
		current, err = server.Store.upstreamByID(id)
		if err == sql.ErrNoRows {
			failure(writer, 404, "not_found", "")
			return
		}
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		if *input.Expected != current.Revision {
			configurationConflict(writer, current.Revision)
			return
		}
	}
	if input.Token == "" && (creating || normalized != current.URL || !current.CredentialConfigured) {
		failure(writer, 400, "new_credential_required", "")
		return
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	defer transaction.Rollback()
	var duplicate bool
	if transaction.QueryRow("SELECT EXISTS(SELECT 1 FROM upstream WHERE name=? AND id<>?)", strings.TrimSpace(input.Name), id).Scan(&duplicate) != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	if duplicate {
		failure(writer, 409, "name_conflict", "")
		return
	}
	revision := current.Revision + 1
	execution := current.ExecutionRevision
	provider := current.Provider
	if creating {
		provider = videoProviderMinimax
	}
	if input.Provider != "" {
		provider = input.Provider
	}
	if creating {
		id, err = server.Store.insertUpstream(transaction, upstreamInsert{
			name:     strings.TrimSpace(input.Name),
			url:      normalized,
			enabled:  *input.Enabled,
			provider: provider,
		})
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		execution = 1
	} else if normalized != current.URL || input.Token != "" || provider != current.Provider {
		// A provider change is a configuration change: it invalidates existing
		// verification evidence and changes which protocol new tasks speak.
		execution++
	}
	encrypted := current.Encrypted
	if input.Token != "" {
		encrypted, err = seal(server.Store.Key, input.Token, upstreamAAD(id, normalized))
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
	}
	if err = server.Store.updateUpstream(transaction, upstreamUpdate{
		id:        id,
		name:      strings.TrimSpace(input.Name),
		url:       normalized,
		token:     encrypted,
		enabled:   *input.Enabled,
		revision:  revision,
		execution: execution,
		provider:  provider,
	}); err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	if server.Store.Schema >= 3 {
		kind := input.SourceKind
		if kind == "" {
			kind = current.SourceKind
		}
		if kind == "" {
			kind = "unspecified"
		}
		if _, err := transaction.Exec("INSERT INTO service_profiles VALUES(?,?) ON CONFLICT(upstream_id) DO UPDATE SET source_kind=excluded.source_kind", id, kind); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		currentSession, _ := server.getSession(request)
		if auditIdentity(transaction, currentSession.UserID, "", "upstream.write", strconv.FormatInt(id, 10)) != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
	}
	if configChanged(transaction) != nil || transaction.Commit() != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	server.configurationChanged()
	value, err := server.Store.upstreamByID(id)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	status := 200
	if creating {
		status = 201
	}
	reply(writer, status, value)
}

type Candidate struct {
	UpstreamID        int64   `json:"upstream_id"`
	RemoteModel       string  `json:"remote_model"`
	Enabled           bool    `json:"enabled"`
	Priority          int     `json:"priority"`
	Weight            int     `json:"weight"`
	ExecutionRevision int64   `json:"execution_revision,omitempty"`
	GenerationHealth  string  `json:"generation_health,omitempty"`
	CooldownUntil     *string `json:"cooldown_until,omitempty"`
}

// modelCandidateInput is the write-side candidate shape as the route editor
// decodes it; the write-gate operation (video_configuration.go) takes the
// transport-neutral form.
type modelCandidateInput struct {
	UpstreamID  int64  `json:"upstream_id"`
	RemoteModel string `json:"remote_model"`
	Enabled     *bool  `json:"enabled"`
	Priority    *int   `json:"priority"`
	Weight      *int   `json:"weight"`
}

func (server *Server) describeModel(value *RouteModel) error {
	for index := range value.Candidates {
		candidate := &value.Candidates[index]
		upstream, err := server.Store.upstreamByID(candidate.UpstreamID)
		if err != nil {
			return err
		}
		candidate.GenerationHealth = "未知（本次启动）"
		health := server.health[healthKey(value.Alias, *candidate, upstream)]
		if health == nil {
			continue
		}
		if health.Cooldown.After(time.Now()) {
			candidate.GenerationHealth = "暂时冷却"
			until := health.Cooldown.UTC().Format(time.RFC3339Nano)
			candidate.CooldownUntil = &until
		} else if !health.Cooldown.IsZero() {
			candidate.GenerationHealth = "待重新尝试"
		} else if health.State == "success" {
			candidate.GenerationHealth = "最近生成成功（非持续健康）"
		} else {
			candidate.GenerationHealth = "最近生成失败（仍参与）"
		}
	}
	return nil
}

type RouteModel struct {
	Strategy   string      `json:"routing_strategy"`
	Alias      string      `json:"alias"`
	Enabled    bool        `json:"enabled"`
	Revision   int64       `json:"revision"`
	Kind       string      `json:"kind"`
	Legacy     *string     `json:"legacy_remote_model"`
	Candidates []Candidate `json:"candidates"`
}

func (store *Store) routeModel(alias string) (RouteModel, error) {
	value := RouteModel{Candidates: []Candidate{}, Kind: endpointChat}
	query := "SELECT m.alias,m.enabled,m.revision,m.legacy_remote_model,coalesce(p.strategy,'weighted') FROM models m LEFT JOIN model_route_policies p ON p.alias=m.alias WHERE m.alias=?"
	destination := []any{&value.Alias, &value.Enabled, &value.Revision, &value.Legacy, &value.Strategy}
	if store.Schema >= 5 {
		query = "SELECT m.alias,m.enabled,m.revision,m.legacy_remote_model,coalesce(p.strategy,'weighted'),coalesce(m.kind,'" + endpointChat + "') FROM models m LEFT JOIN model_route_policies p ON p.alias=m.alias WHERE m.alias=?"
		destination = append(destination, &value.Kind)
	}
	err := store.DB.QueryRow(query, alias).Scan(destination...)
	if err != nil {
		return value, err
	}
	rows, err := store.DB.Query("SELECT upstream_id,remote_model,enabled,priority,weight,execution_revision FROM route_candidates WHERE alias=? ORDER BY upstream_id", alias)
	if err != nil {
		return value, err
	}
	defer rows.Close()
	for rows.Next() {
		var candidate Candidate
		if err = rows.Scan(&candidate.UpstreamID, &candidate.RemoteModel, &candidate.Enabled, &candidate.Priority, &candidate.Weight, &candidate.ExecutionRevision); err != nil {
			return value, err
		}
		value.Candidates = append(value.Candidates, candidate)
	}
	return value, rows.Err()
}

func (server *Server) routeModels(writer http.ResponseWriter, request *http.Request) {
	alias := strings.TrimPrefix(request.URL.Path, "/admin/api/models/")
	collection := request.URL.Path == "/admin/api/models"
	if !collection && !validAlias(alias) {
		failure(writer, 404, "not_found", "")
		return
	}
	if request.Method == http.MethodGet {
		server.mu.RLock()
		defer server.mu.RUnlock()
		if !collection {
			value, err := server.Store.routeModel(alias)
			if err == nil {
				err = server.describeModel(&value)
			}
			if err == sql.ErrNoRows {
				failure(writer, 404, "not_found", "")
			} else if err != nil {
				failure(writer, 503, "storage_unavailable", "")
			} else {
				reply(writer, 200, value)
			}
			return
		}
		limit, ok := pageLimit(request)
		cursor := request.URL.Query().Get("cursor")
		if !ok || cursor != "" && !validAlias(cursor) {
			failure(writer, 400, "invalid_cursor", "")
			return
		}
		rows, err := server.Store.DB.Query("SELECT alias FROM models WHERE alias>? ORDER BY alias LIMIT ?", cursor, limit+1)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		aliases := []string{}
		for rows.Next() {
			var name string
			if rows.Scan(&name) != nil {
				rows.Close()
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			aliases = append(aliases, name)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		var next any
		if len(aliases) > limit {
			aliases = aliases[:limit]
			next = aliases[len(aliases)-1]
		}
		list := []RouteModel{}
		for _, name := range aliases {
			value, err := server.Store.routeModel(name)
			if err == nil {
				err = server.describeModel(&value)
			}
			if err != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			list = append(list, value)
		}
		reply(writer, 200, map[string]any{"data": list, "next_cursor": next})
		return
	}
	creating := collection && request.Method == http.MethodPost
	if !creating && !(request.Method == http.MethodPatch && !collection) {
		failure(writer, 405, "method_not_allowed", "")
		return
	}
	var input struct {
		Alias      string                 `json:"alias"`
		Kind       *string                `json:"kind"`
		Strategy   *string                `json:"routing_strategy"`
		Enabled    *bool                  `json:"enabled"`
		Expected   *int64                 `json:"expected_revision"`
		Candidates *[]modelCandidateInput `json:"candidates"`
	}
	if jsonInput(writer, request, &input) != nil || input.Enabled == nil || input.Candidates == nil || len(*input.Candidates) > 100 || !creating && (input.Expected == nil || input.Alias != "") {
		failure(writer, 400, "invalid_request", "")
		return
	}
	if input.Strategy != nil && *input.Strategy != "weighted" && *input.Strategy != "low_latency" {
		failure(writer, 400, "invalid_routing_strategy", "")
		return
	}
	if input.Kind != nil && *input.Kind != endpointChat && *input.Kind != endpointEmbeddings && *input.Kind != endpointVideo && *input.Kind != endpointSpeech {
		failure(writer, 400, "invalid_model_kind", "")
		return
	}
	// The video capability needs the provider-ownership storage level (declared
	// in video_schema.go); speech needs its own kind level. Chat/embeddings
	// keep their schema 5 gate.
	if input.Kind != nil && (server.Store.Schema < 5 || (*input.Kind == endpointVideo && server.Store.Schema < videoProviderSchemaLevel) || (*input.Kind == endpointSpeech && server.Store.Schema < speechKindSchema)) {
		failure(writer, 400, "invalid_model_kind", "")
		return
	}
	if creating {
		alias = input.Alias
	}
	if !validAlias(alias) {
		failure(writer, 400, "invalid_model", "")
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	current, err := server.Store.routeModel(alias)
	if creating && err == nil {
		failure(writer, 409, "alias_conflict", "")
		return
	}
	if !creating && err == sql.ErrNoRows {
		failure(writer, 404, "not_found", "")
		return
	}
	if err != nil && err != sql.ErrNoRows {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	if !creating && current.Revision != *input.Expected {
		configurationConflict(writer, current.Revision)
		return
	}
	seen := map[int64]bool{}
	for _, candidate := range *input.Candidates {
		if candidate.UpstreamID < 1 || seen[candidate.UpstreamID] || !validName(candidate.RemoteModel) || candidate.Enabled == nil || candidate.Priority == nil || candidate.Weight == nil || *candidate.Priority < 0 || *candidate.Priority > 100 || *candidate.Weight < 1 || *candidate.Weight > 100 {
			failure(writer, 400, "invalid_route_candidate", "")
			return
		}
		seen[candidate.UpstreamID] = true
		var exists bool
		if server.Store.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM upstream WHERE id=?)", candidate.UpstreamID).Scan(&exists) != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		if !exists {
			failure(writer, 400, "invalid_route_candidate", "")
			return
		}
	}
	// A video alias must resolve to exactly one provider and, for Seedance, the
	// fixed remote model. The write-side gate is one application operation
	// (video_configuration.go) so this handler only maps transport input to it;
	// the submit path repeats the rule as the final server boundary (R1/R2,
	// AC-1.4).
	effectiveKind := current.Kind
	if creating {
		effectiveKind = endpointChat
	}
	if input.Kind != nil {
		effectiveKind = *input.Kind
	}
	if effectiveKind == endpointVideo && len(*input.Candidates) > 0 {
		writeCandidates := make([]videoModelWriteCandidate, 0, len(*input.Candidates))
		for _, candidate := range *input.Candidates {
			writeCandidates = append(writeCandidates, videoModelWriteCandidate{upstreamID: candidate.UpstreamID, remoteModel: candidate.RemoteModel})
		}
		if code := videoModelWriteGate(server.Store, writeCandidates); code != "" {
			failure(writer, 400, code, "")
			return
		}
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	defer transaction.Rollback()
	if creating {
		if server.Store.Schema >= 5 {
			kind := endpointChat
			if input.Kind != nil {
				kind = *input.Kind
			}
			_, err = transaction.Exec("INSERT INTO models(alias,enabled,revision,kind) VALUES(?,?,1,?)", alias, *input.Enabled, kind)
		} else {
			_, err = transaction.Exec("INSERT INTO models(alias,enabled,revision) VALUES(?,?,1)", alias, *input.Enabled)
		}
	} else if server.Store.Schema >= 5 && input.Kind != nil {
		_, err = transaction.Exec("UPDATE models SET enabled=?,revision=revision+1,kind=?,legacy_remote_model=CASE WHEN ? THEN NULL ELSE legacy_remote_model END WHERE alias=?", *input.Enabled, *input.Kind, len(*input.Candidates) > 0, alias)
	} else {
		_, err = transaction.Exec("UPDATE models SET enabled=?,revision=revision+1,legacy_remote_model=CASE WHEN ? THEN NULL ELSE legacy_remote_model END WHERE alias=?", *input.Enabled, len(*input.Candidates) > 0, alias)
	}
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	strategy := current.Strategy
	if strategy == "" {
		strategy = "weighted"
	}
	if input.Strategy != nil {
		strategy = *input.Strategy
	}
	if _, err = transaction.Exec("INSERT INTO model_route_policies VALUES(?,?) ON CONFLICT(alias) DO UPDATE SET strategy=excluded.strategy", alias, strategy); err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	if _, err = transaction.Exec("DELETE FROM route_candidates WHERE alias=?", alias); err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	for _, candidate := range *input.Candidates {
		execution := int64(1)
		for _, previous := range current.Candidates {
			if previous.UpstreamID == candidate.UpstreamID {
				execution = previous.ExecutionRevision
				if previous.RemoteModel != candidate.RemoteModel {
					execution++
				}
			}
		}
		if _, err = transaction.Exec("INSERT INTO route_candidates VALUES(?,?,?,?,?,?,?)", alias, candidate.UpstreamID, candidate.RemoteModel, *candidate.Enabled, *candidate.Priority, *candidate.Weight, execution); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
	}
	if server.Store.Schema >= 3 {
		currentSession, _ := server.getSession(request)
		if auditIdentity(transaction, currentSession.UserID, "", "model.write", alias) != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
	}
	if configChanged(transaction) != nil || transaction.Commit() != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	for _, candidate := range current.Candidates {
		for _, replacement := range *input.Candidates {
			if candidate.UpstreamID == replacement.UpstreamID && candidate.RemoteModel != replacement.RemoteModel {
				prefix := fmt.Sprintf("%s:%d:", alias, candidate.UpstreamID)
				for key := range server.health {
					if strings.HasPrefix(key, prefix) {
						delete(server.health, key)
					}
				}
			}
		}
	}
	server.configurationChanged()
	value, err := server.Store.routeModel(alias)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	status := 200
	if creating {
		status = 201
	}
	reply(writer, status, value)
}

// probeResult carries one outbound /models probe outcome. code is empty only
// when the response is a protocol-valid OpenAI-compatible listing, in which
// case ids holds the raw model IDs exactly as the upstream sent them.
type probeResult struct {
	status *int
	code   string
	ids    []string
}

// probeModels is the shared outbound probe behind both the service check and
// the model-list read: unseal the service credential, request {URL}/models,
// cap the body at 1 MiB and validate the same protocol shape as the check.
// It performs no writes, takes no locks and never surfaces credentials.
func (server *Server) probeModels(ctx context.Context, upstream Upstream, id int64) probeResult {
	result := probeResult{code: "upstream_connection_failed"}
	token, err := unseal(server.Store.Key, upstream.Encrypted, upstreamAAD(id, upstream.URL))
	if err == nil {
		outgoing, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream.URL+"/models", nil)
		if err == nil {
			outgoing.Header.Set("Authorization", "Bearer "+token)
			response, err := server.client.Do(outgoing)
			if err == nil {
				result.status = &response.StatusCode
				result.code = "upstream_http_error"
				if response.StatusCode >= 200 && response.StatusCode < 300 {
					data, readErr := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
					var listing struct {
						Object string `json:"object"`
						Data   []struct {
							ID string `json:"id"`
						} `json:"data"`
					}
					mediaType, _, typeErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
					valid := typeErr == nil && mediaType == "application/json" && readErr == nil && len(data) <= 1<<20 && json.Unmarshal(data, &listing) == nil && listing.Object == "list" && listing.Data != nil
					for _, model := range listing.Data {
						valid = valid && strings.TrimSpace(model.ID) != ""
					}
					if valid {
						result.code = ""
						result.ids = make([]string, 0, len(listing.Data))
						for _, model := range listing.Data {
							result.ids = append(result.ids, model.ID)
						}
					} else {
						result.code = "upstream_protocol_error"
					}
				} else if response.StatusCode == 401 || response.StatusCode == 403 {
					result.code = "upstream_rejected"
				}
				response.Body.Close()
			}
		}
	}
	return result
}

func (server *Server) checkUpstream(writer http.ResponseWriter, request *http.Request, id int64) {
	if request.Method != http.MethodPost {
		failure(writer, 405, "method_not_allowed", "")
		return
	}
	var input struct {
		Expected *int64 `json:"expected_execution_revision"`
	}
	if jsonInput(writer, request, &input) != nil || input.Expected == nil {
		failure(writer, 400, "invalid_request", "")
		return
	}
	server.mu.Lock()
	value, err := server.Store.upstreamByID(id)
	if err != nil || value.ExecutionRevision != *input.Expected || server.checking[id] || !value.Enabled || !value.CredentialConfigured {
		checking := server.checking[id]
		server.mu.Unlock()
		switch {
		case err == sql.ErrNoRows:
			failure(writer, 404, "not_found", "")
		case err != nil:
			failure(writer, 503, "storage_unavailable", "")
		case value.ExecutionRevision != *input.Expected:
			failure(writer, 409, "configuration_conflict", "")
		case checking:
			failure(writer, 409, "check_in_progress", "")
		default:
			failure(writer, 400, "upstream_unavailable", "")
		}
		return
	}
	started := time.Now()
	check := CheckResult{ExecutionRevision: value.ExecutionRevision, State: "checking", Started: started.UTC().Format(time.RFC3339Nano)}
	result, err := server.Store.DB.Exec("INSERT INTO upstream_checks(upstream_id,execution_revision,state,started_at,error_code) VALUES(?,?,'checking',?,'')", id, value.ExecutionRevision, check.Started)
	if err != nil {
		server.mu.Unlock()
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	check.ID, err = result.LastInsertId()
	if err != nil {
		server.mu.Unlock()
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	server.checking[id] = true
	server.mu.Unlock()
	defer func() { server.mu.Lock(); delete(server.checking, id); server.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(request.Context(), 10*time.Second)
	defer cancel()
	check.State = "failed"
	check.Code = "upstream_connection_failed"
	probe := server.probeModels(ctx, value, id)
	check.Status = probe.status
	check.Code = probe.code
	if probe.code == "" {
		check.State = "success"
	}
	if request.Context().Err() != nil {
		check.State = "canceled"
		check.Code = "client_canceled"
	} else if ctx.Err() != nil {
		check.State = "failed"
		check.Code = "upstream_timeout"
	}
	finished := time.Now().UTC().Format(time.RFC3339Nano)
	duration := time.Since(started).Milliseconds()
	check.Finished = &finished
	check.Duration = &duration
	cleanup, release := context.WithTimeout(context.Background(), 2*time.Second)
	defer release()
	if _, err = server.Store.DB.ExecContext(cleanup, "UPDATE upstream_checks SET state=?,finished_at=?,duration_ms=?,error_code=?,upstream_status=? WHERE id=?", check.State, finished, duration, check.Code, check.Status, check.ID); err != nil {
		server.storageFailure()
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	server.mu.RLock()
	var execution int64
	err = server.Store.DB.QueryRow("SELECT execution_revision FROM upstream WHERE id=?", id).Scan(&execution)
	server.mu.RUnlock()
	check.Applicable = err == nil && execution == check.ExecutionRevision
	reply(writer, 200, check)
}

// upstreamModels answers POST /admin/api/upstreams/{id}/models: it reads the
// remote model list with the service's private credential. The listing is
// transient (nothing is stored, no upstream_checks row), shares the check's
// checking[id] reentry guard, and reports five distinguishable outbound
// failure codes. Any failure leaves every table untouched.
func (server *Server) upstreamModels(writer http.ResponseWriter, request *http.Request, id int64) {
	if request.Method != http.MethodPost {
		failure(writer, 405, "method_not_allowed", "")
		return
	}
	var input struct {
		Expected *int64 `json:"expected_execution_revision"`
	}
	if jsonInput(writer, request, &input) != nil || input.Expected == nil {
		failure(writer, 400, "invalid_request", "")
		return
	}
	server.mu.Lock()
	value, err := server.Store.upstreamByID(id)
	if err != nil || value.ExecutionRevision != *input.Expected || server.checking[id] || !value.Enabled || !value.CredentialConfigured {
		checking := server.checking[id]
		server.mu.Unlock()
		switch {
		case err == sql.ErrNoRows:
			failure(writer, 404, "not_found", "")
		case err != nil:
			failure(writer, 503, "storage_unavailable", "")
		case value.ExecutionRevision != *input.Expected:
			failure(writer, 409, "configuration_conflict", "")
		case checking:
			failure(writer, 409, "check_in_progress", "")
		default:
			failure(writer, 400, "upstream_unavailable", "")
		}
		return
	}
	started := time.Now()
	server.checking[id] = true
	server.mu.Unlock()
	defer func() { server.mu.Lock(); delete(server.checking, id); server.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(request.Context(), 10*time.Second)
	defer cancel()
	probe := server.probeModels(ctx, value, id)
	code := probe.code
	if request.Context().Err() != nil {
		// The caller is gone; the classification only has to stay safe.
		code = "upstream_connection_failed"
	} else if ctx.Err() != nil {
		code = "upstream_timeout"
	}
	switch code {
	case "":
	case "upstream_timeout":
		failure(writer, 504, code, "")
		return
	case "upstream_rejected", "upstream_protocol_error", "upstream_http_error":
		failure(writer, 502, code, "")
		return
	default:
		failure(writer, 502, "upstream_connection_failed", "")
		return
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, name := range probe.ids {
		if seen[name] {
			continue
		}
		seen[name] = true
		ids = append(ids, name)
	}
	sort.Strings(ids)
	reply(writer, 200, map[string]any{"upstream_id": id, "execution_revision": value.ExecutionRevision, "fetched_at": time.Now().UTC().Format(time.RFC3339Nano), "duration_ms": time.Since(started).Milliseconds(), "data": ids})
}

// importOneModel performs one item's independent transaction: validate, skip
// on an existing (upstream, remote) route candidate, refuse on an alias
// conflict, otherwise insert model + weighted policy + single candidate with
// the same defaults as the manual editor. It returns the result entry and the
// item outcome ("imported", "skipped" or "failed"); a failing item rolls back
// alone and never touches already-imported items.
func (server *Server) importOneModel(currentSession session, id int64, remote, alias, kind string) (map[string]any, string) {
	entry := map[string]any{"remote_model": remote, "alias": alias, "kind": kind, "status": "failed", "code": "invalid_model"}
	if !validAlias(alias) {
		return entry, "failed"
	}
	entry["code"] = "invalid_route_candidate"
	if !validName(remote) {
		return entry, "failed"
	}
	if kind == endpointVideo {
		// The same write-side operation the route editor calls: a batch targets
		// one upstream, so its single candidate is the whole submitted
		// configuration and the operation's provider-agreement rule is trivially
		// satisfied while the per-candidate rule still applies.
		if code := videoModelWriteGate(server.Store, []videoModelWriteCandidate{{upstreamID: id, remoteModel: remote}}); code != "" {
			entry["code"] = code
			return entry, "failed"
		}
	}
	var existing string
	err := server.Store.DB.QueryRow("SELECT m.alias FROM route_candidates c JOIN models m ON m.alias=c.alias WHERE c.upstream_id=? AND c.remote_model=?", id, remote).Scan(&existing)
	if err == nil {
		entry["status"] = "skipped"
		entry["code"] = "already_imported"
		entry["existing_alias"] = existing
		return entry, "skipped"
	}
	if err != sql.ErrNoRows {
		entry["code"] = "storage_unavailable"
		return entry, "failed"
	}
	entry["code"] = "alias_conflict"
	if _, err := server.Store.routeModel(alias); err == nil {
		return entry, "failed"
	} else if err != sql.ErrNoRows {
		entry["code"] = "storage_unavailable"
		return entry, "failed"
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		entry["code"] = "storage_unavailable"
		return entry, "failed"
	}
	rollback := func(code string) (map[string]any, string) {
		transaction.Rollback()
		entry["code"] = code
		return entry, "failed"
	}
	// A unique violation here can only be the alias (the candidate key is
	// checked above and callers hold server.mu); the design presents it as an
	// alias conflict instead of a storage failure.
	//
	// The chosen capability is written explicitly. Schema levels that do not
	// know the column (or the video domain) were rejected before any write, so
	// the chat-only legacy INSERT can never silently turn a non-chat import
	// into a chat model.
	if server.Store.Schema >= 5 {
		_, err = transaction.Exec("INSERT INTO models(alias,enabled,revision,kind) VALUES(?,true,1,?)", alias, kind)
	} else {
		_, err = transaction.Exec("INSERT INTO models(alias,enabled,revision) VALUES(?,true,1)", alias)
	}
	if err != nil {
		return rollback("alias_conflict")
	}
	if _, err := transaction.Exec("INSERT INTO model_route_policies VALUES(?,?) ON CONFLICT(alias) DO UPDATE SET strategy=excluded.strategy", alias, "weighted"); err != nil {
		return rollback("storage_unavailable")
	}
	if _, err := transaction.Exec("INSERT INTO route_candidates VALUES(?,?,?,?,?,?,?)", alias, id, remote, true, 0, 1, 1); err != nil {
		return rollback("storage_unavailable")
	}
	if server.Store.Schema >= 3 && auditIdentity(transaction, currentSession.UserID, "", "model.write", alias) != nil {
		return rollback("storage_unavailable")
	}
	if configChanged(transaction) != nil || transaction.Commit() != nil {
		entry["code"] = "storage_unavailable"
		return entry, "failed"
	}
	entry["status"] = "imported"
	entry["code"] = ""
	return entry, "imported"
}

// importUpstreamModels answers POST /admin/api/upstreams/{id}/import-models.
// The service only needs to exist (matching the manual model editor's
// candidate check); each item commits in its own transaction under the same
// server.mu mutex as every other configuration write, and the batch response
// reports a per-item result instead of a fabricated success. No grant table
// is ever written: imported models stay invisible to tenants and keys until
// they are explicitly authorized through the existing entries.
func (server *Server) importUpstreamModels(writer http.ResponseWriter, request *http.Request, id int64) {
	if request.Method != http.MethodPost {
		failure(writer, 405, "method_not_allowed", "")
		return
	}
	var input struct {
		Kind  *string `json:"kind"`
		Items *[]struct {
			RemoteModel string `json:"remote_model"`
			Alias       string `json:"alias"`
		} `json:"items"`
	}
	if jsonInput(writer, request, &input) != nil || input.Items == nil || len(*input.Items) == 0 || len(*input.Items) > 100 {
		failure(writer, 400, "invalid_request", "")
		return
	}
	// The capability is chosen for the whole batch and defaults to chat, the
	// same default as the manual editor. Validation matches routeModels: an
	// unknown value, embeddings below schema 5 or video below provider
	// ownership rejects the entire batch before any transaction or shared-state
	// write.
	kind := endpointChat
	if input.Kind != nil {
		kind = *input.Kind
	}
	if kind != endpointChat && kind != endpointEmbeddings && kind != endpointVideo {
		failure(writer, 400, "invalid_model_kind", "")
		return
	}
	if (kind != endpointChat && server.Store.Schema < 5) || (kind == endpointVideo && server.Store.Schema < videoProviderSchemaLevel) {
		failure(writer, 400, "invalid_model_kind", "")
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if _, err := server.Store.upstreamByID(id); err != nil {
		if err == sql.ErrNoRows {
			failure(writer, 404, "not_found", "")
		} else {
			failure(writer, 503, "storage_unavailable", "")
		}
		return
	}
	currentSession, _ := server.getSession(request)
	results := make([]map[string]any, 0, len(*input.Items))
	imported, skipped := 0, 0
	for _, item := range *input.Items {
		entry, outcome := server.importOneModel(currentSession, id, item.RemoteModel, item.Alias, kind)
		results = append(results, entry)
		if outcome == "imported" {
			imported++
		} else if outcome == "skipped" {
			skipped++
		}
	}
	if imported > 0 {
		server.configurationChanged()
	}
	reply(writer, 200, map[string]any{"upstream_id": id, "kind": kind, "results": results, "imported": imported, "skipped": skipped, "failed": len(*input.Items) - imported - skipped})
}
