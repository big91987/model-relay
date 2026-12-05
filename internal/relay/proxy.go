package relay

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// gatewayIdentity is the one identity seam shared by the public Bearer route
// and the console's session-authenticated playground route. KeyID is the key
// the request is attributed to; OK is the identity conclusion made before the
// request lifecycle starts; Refresh re-checks it under server.mu before Start;
// Confirm re-checks it inside the admission transaction, so a revoked,
// disabled, expired or reassigned key stops working on the very next call.
type gatewayIdentity struct {
	KeyID   string
	OK      bool
	Refresh func() (string, bool)
	Confirm func(*sql.Tx) bool
}

// gatewayResolver is the entry-specific half of gateway authentication: it
// answers which key a request is attributed to and whether that identity is
// currently usable, both at entry and again against any statement source. The
// entry adapter owns only this policy; the gateway lifecycle owns how the
// answer becomes a gatewayIdentity.
type gatewayResolver interface {
	initial() (keyID string, exists, usable bool)
	recheck(identityQuery) (keyID string, exists, usable bool)
}

// gatewayIdentityContextKey carries the entry's gatewayIdentity to the shared
// request lifecycle. The entry installs it once; beginAttempt re-checks it
// through refreshGatewayIdentity, so the routing loop never receives an
// identity callback as a parameter and the seam stays the single owner of how
// an entry's identity is confirmed.
type gatewayIdentityContextKey struct{}

// refreshGatewayIdentity re-checks the identity installed at the gateway
// entry. It is the lifecycle's one seam call, the same shape as the public
// route's former server.appID(request) recheck.
func (server *Server) refreshGatewayIdentity(request *http.Request) (string, bool) {
	identity, ok := request.Context().Value(gatewayIdentityContextKey{}).(gatewayIdentity)
	if !ok {
		return "", false
	}
	return identity.Refresh()
}

// gatewayIdentityFor builds the identity seam once for every gateway entry.
// exists separates a key outside the entry's scope (record.key_id stays empty
// so it is indistinguishable from an absent key) from a known but unusable key
// (attributed to that key). The pre-Start refresh and the admission-transaction
// confirmation both re-run the same resolver, so an entry cannot forget either
// re-check.
func (server *Server) gatewayIdentityFor(resolver gatewayResolver) gatewayIdentity {
	keyID, exists, usable := resolver.initial()
	attributed := keyID
	if !exists {
		attributed = ""
	}
	return gatewayIdentity{
		KeyID: attributed,
		OK:    usable,
		Refresh: func() (string, bool) {
			keyID, exists, usable := resolver.recheck(server.Store.DB)
			if !exists {
				return "", false
			}
			return keyID, usable
		},
		Confirm: func(transaction *sql.Tx) bool {
			_, _, usable := resolver.recheck(transaction)
			return usable
		},
	}
}

// bearerIdentity resolves the public gateway identity from the Authorization
// credential. initial is the entry-time identifyKey conclusion; recheck
// re-derives it exactly as the public route always has (legacy app-key digest
// below schema 3, generation identity above it).
type bearerIdentity struct {
	server     *Server
	request    *http.Request
	credential string
	keyID      string
	usable     bool
}

func (identity bearerIdentity) initial() (string, bool, bool) {
	return identity.keyID, true, identity.usable
}

func (identity bearerIdentity) recheck(query identityQuery) (string, bool, bool) {
	if identity.server.Store.Schema >= 3 {
		keyID, valid := generationIdentity(query, identity.credential, identity.server.Store.now())
		return keyID, keyID != "", valid
	}
	// Admission transactions exist only on schema 3+, so this branch is reached
	// from the pre-Start refresh; keep the legacy app-key rule in appID.
	keyID, valid := identity.server.appID(identity.request)
	return keyID, keyID != "", valid
}

func (server *Server) generate(writer http.ResponseWriter, request *http.Request, endpoint string) {
	server.mu.RLock()
	keyID, ok := server.identifyKey(request)
	server.mu.RUnlock()
	resolver := bearerIdentity{
		server:     server,
		request:    request,
		credential: strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "),
		keyID:      keyID,
		usable:     ok,
	}
	server.serveGeneration(writer, request, endpoint, server.gatewayIdentityFor(resolver))
}

func (server *Server) serveGeneration(writer http.ResponseWriter, request *http.Request, endpoint string, identity gatewayIdentity) {
	// The entry seam installs the identity once; the shared lifecycle and the
	// routing loop re-check it through refreshGatewayIdentity without taking an
	// authentication callback as an argument.
	request = request.WithContext(context.WithValue(request.Context(), gatewayIdentityContextKey{}, identity))
	// One contract per gateway route: request validation, capability
	// mismatch code, admission policy and transport seams all come from this
	// descriptor instead of being re-derived downstream.
	contract := contractFor(endpoint)
	ctx, cancel := context.WithTimeout(request.Context(), server.Config.TotalTimeout)
	defer cancel()
	id := randomSecret(16)
	writer.Header().Set("X-Request-ID", id)
	started := time.Now()
	record := Record{ID: id, Time: started.UTC().Format(time.RFC3339Nano)}
	if server.Store.Schema >= 3 {
		record.Time = server.Store.now().Format(time.RFC3339Nano)
	}
	keyID, ok := identity.KeyID, identity.OK
	record.KeyID = keyID
	if server.degraded.Load() {
		failure(writer, 503, "storage_unavailable", id)
		return
	}
	var configEpoch uint64
	finish := func(state, code string) bool {
		if request.Context().Err() != nil {
			state = "canceled"
			code = "client_canceled"
		}
		record.State = state
		record.Code = code
		if state != "success" {
			record.SuccessfulUpstream = nil
		}
		elapsed := time.Since(started).Milliseconds()
		record.Duration = &elapsed
		if err := server.Store.Finish(record); err != nil {
			server.storageFailureCause("finish", err)
			return false
		}
		server.mu.Lock()
		if state == "success" && configEpoch == server.configEpoch {
			server.successID = id
		} else if server.successID == id {
			server.successID = ""
		}
		server.mu.Unlock()
		return true
	}
	rejectWith := func(status int, code string, write func()) {
		if err := server.Store.Start(record); err != nil {
			server.storageFailureCause("start_rejected", err)
			failure(writer, 503, "storage_unavailable", id)
			return
		}
		if !finish("rejected", code) {
			failure(writer, 503, "storage_unavailable", id)
			return
		}
		write()
	}
	reject := func(status int, code string) {
		rejectWith(status, code, func() { failure(writer, status, code, id) })
	}
	if !ok {
		if keyID != "" {
			controller := http.NewResponseController(writer)
			_ = controller.SetReadDeadline(time.Now().Add(10 * time.Second))
			data, readErr := io.ReadAll(http.MaxBytesReader(writer, request.Body, 1<<20))
			_ = controller.SetReadDeadline(time.Time{})
			if readErr == nil {
				_, alias, stream, code, _ := contract.validateRequestBody(data)
				if code == "" && validAlias(alias) {
					record.Alias, record.Stream = alias, stream
					_ = server.Store.DB.QueryRow("SELECT remote_model FROM route_candidates WHERE alias=? ORDER BY upstream_id LIMIT 1", alias).Scan(&record.Model)
				}
			}
		}
		reject(401, "unauthorized")
		return
	}
	kind, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		reject(400, "invalid_request")
		return
	}
	controller := http.NewResponseController(writer)
	_ = controller.SetReadDeadline(time.Now().Add(10 * time.Second))
	data, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 1<<20))
	_ = controller.SetReadDeadline(time.Time{})
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			reject(413, "request_too_large")
		} else {
			reject(400, "invalid_request")
		}
		return
	}
	payload, alias, stream, code, param := contract.validateRequestBody(data)
	if validAlias(alias) {
		record.Alias = alias
	}
	record.Stream = stream
	if code != "" {
		if param != "" {
			rejectWith(400, code, func() { paramFailure(writer, 400, code, id, param) })
		} else {
			reject(400, code)
		}
		return
	}
	if server.Store.Schema >= 3 {
		if allowed, code := server.Store.authorizeModel(keyID, alias); !allowed {
			status := 403
			if code == "storage_unavailable" {
				status = 503
			}
			reject(status, code)
			return
		}
	}
	server.mu.Lock()
	keyID, ok = identity.Refresh()
	if !ok {
		server.mu.Unlock()
		reject(401, "unauthorized")
		return
	}
	snapshot, err := server.snapshot(alias)
	server.mu.Unlock()
	if err != nil || !snapshot.Model.Enabled {
		if err != nil && err != sql.ErrNoRows {
			reject(503, "storage_unavailable")
		} else {
			reject(404, "model_unavailable")
		}
		return
	}
	// Capability check: the alias kind must match the endpoint contract. It is
	// evaluated after authorization so unauthorized callers learn nothing about
	// model configuration, and before Start so the rejection is recorded like
	// every other local refusal.
	if capability := snapshot.Model.Kind; capability != endpoint {
		reject(400, contract.kindMismatch)
		return
	}
	configEpoch = snapshot.Epoch
	record.ConfigRevision = snapshot.ConfigRevision
	record.ModelRevision = snapshot.Model.Revision
	if err := server.Store.Start(record); err != nil {
		server.storageFailureCause("start", err)
		failure(writer, 503, "storage_unavailable", id)
		return
	}
	if server.Store.Schema >= 3 {
		server.mu.Lock()
		code, status, prior, retryAfter := server.Store.admitWith(record, snapshot, contract, payload, request, identity.Confirm)
		server.mu.Unlock()
		if code != "" {
			finish("rejected", code)
			if prior != "" {
				writer.Header().Set("X-Request-ID", prior)
				failure(writer, status, code, prior)
				return
			}
			// Only the tenant/key RPM rules report a recovery wait; every other
			// admission rejection keeps the historical envelope.
			if retryAfter > 0 {
				retryFailure(writer, status, code, id, retryAfter)
				return
			}
			failure(writer, status, code, id)
			return
		}
	}
	server.routedGenerate(writer, request, ctx, &record, payload, snapshot, contract, finish)
}
func classify(ctx context.Context, err error, stream bool) (int, string, string) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return 499, "canceled", "client_canceled"
	}
	var network net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout() {
		return 504, "timeout", "upstream_timeout"
	}
	if stream {
		return 502, "stream_interrupted", "stream_interrupted"
	}
	return 502, "upstream_failed", "upstream_connection_failed"
}
func (server *Server) stream(writer http.ResponseWriter, request *http.Request, ctx context.Context, response *http.Response, record *Record, finish func(string, string) bool, measurement *latencyMeasurement) {
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4096), 256*1024)
	var timedOut atomic.Bool
	timer := time.AfterFunc(server.Config.IdleTimeout, func() { timedOut.Store(true); response.Body.Close() })
	defer timer.Stop()
	opened := false
	controller := http.NewResponseController(writer)
	write := func(data string) error {
		setWriteDeadline(writer, ctx)
		if !opened {
			writer.Header().Set("Content-Type", "text/event-stream")
			opened = true
		}
		if _, err := io.WriteString(writer, data); err != nil {
			return err
		}
		return controller.Flush()
	}
	fail := func(status int, state, code string) {
		if !finish(state, code) {
			status = 503
			code = "storage_unavailable"
		}
		if !opened {
			failure(writer, status, code, record.ID)
			return
		}
		value, _ := json.Marshal(map[string]any{"error": map[string]string{"type": "relay_error", "code": code, "message": "Stream incomplete"}, "request_id": record.ID})
		_ = write("event: error\ndata: " + string(value) + "\n\n")
	}
	var lines []string
	eventBytes := 0
	total := 0
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		eventBytes += len(line) + 1
		total += len(line) + 1
		if eventBytes > 256*1024 || total > 32<<20 || !utf8.ValidString(line) {
			fail(502, "stream_interrupted", "upstream_protocol_error")
			return
		}
		if line != "" {
			if !strings.HasPrefix(line, ":") && line != "data" && !strings.HasPrefix(line, "data:") {
				fail(502, "stream_interrupted", "upstream_protocol_error")
				return
			}
			lines = append(lines, line)
			continue
		}
		var dataLines []string
		var comments []string
		for _, entry := range lines {
			if strings.HasPrefix(entry, ":") {
				comments = append(comments, entry)
			} else {
				value := strings.TrimPrefix(entry, "data")
				value = strings.TrimPrefix(value, ":")
				value = strings.TrimPrefix(value, " ")
				dataLines = append(dataLines, value)
			}
		}
		lines = nil
		eventBytes = 0
		if len(dataLines) == 0 {
			if opened && len(comments) > 0 {
				if write(strings.Join(comments, "\n")+"\n\n") != nil {
					finish("canceled", "downstream_write_failed")
					return
				}
			}
			continue
		}
		payload := strings.Join(dataLines, "\n")
		if payload == "[DONE]" {
			if !opened {
				fail(502, "stream_interrupted", "upstream_protocol_error")
				return
			}
			if ctx.Err() != nil || timedOut.Load() {
				status, state, code := classify(ctx, context.DeadlineExceeded, true)
				fail(status, state, code)
				return
			}
			if !finish("success", "") {
				value := `event: error` + "\ndata: {\"error\":{\"code\":\"storage_unavailable\"}}\n\n"
				_ = write(value)
				return
			}
			if request.Context().Err() != nil {
				finish("canceled", "client_canceled")
				return
			}
			if write("data: [DONE]\n\n") != nil {
				finish("canceled", "downstream_write_failed")
			} else if request.Context().Err() != nil {
				finish("canceled", "client_canceled")
			}
			return
		}
		value, ok := validResponse([]byte(payload), true)
		if !ok {
			fail(502, "stream_interrupted", "upstream_protocol_error")
			return
		}
		if _, exists := object(value["usage"]); exists {
			record.Usage = usageFrom(value)
		}
		if !timer.Reset(server.Config.IdleTimeout) || timedOut.Load() {
			fail(504, "timeout", "upstream_timeout")
			return
		}
		measured := server.routingNow()
		effective := outputDelta(value)
		if write("data: "+strings.Join(dataLines, "\ndata: ")+"\n\n") != nil {
			finish("canceled", "downstream_write_failed")
			return
		}
		if effective {
			measurement.mark(measured)
		}
	}
	err := scanner.Err()
	if errors.Is(err, bufio.ErrTooLong) {
		fail(502, "stream_interrupted", "upstream_protocol_error")
		return
	}
	if timedOut.Load() {
		err = context.DeadlineExceeded
	}
	if err == nil {
		fail(502, "stream_interrupted", "upstream_protocol_error")
		return
	}
	status, state, code := classify(ctx, err, true)
	if timedOut.Load() {
		status = 504
		state = "timeout"
		code = "upstream_timeout"
	}
	fail(status, state, code)
}
