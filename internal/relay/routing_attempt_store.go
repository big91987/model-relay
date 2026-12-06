package relay

import (
	"context"
	"encoding/json"

	"model-relay/internal/routingpolicy"
)

// recordRouteAttempt writes one selection round as a single transaction: every
// route decision, its selection evidence, and (when a candidate was chosen) the
// dispatching attempt row. A failure leaves no partial rows, so a request that
// was not dispatched never claims a decision or attempt it did not take.
func (store *Store) recordRouteAttempt(requestID string, plan routingpolicy.Plan, attempt *Attempt) error {
	return retryStorageWait("begin_attempt", storageAttempts, func() error {
		cleanup, release := context.WithTimeout(context.Background(), storageAttemptTimeout)
		defer release()
		transaction, err := store.DB.BeginTx(cleanup, nil)
		if err != nil {
			return err
		}
		defer transaction.Rollback()
		for _, decision := range plan.Decisions {
			if _, err := transaction.ExecContext(cleanup, "INSERT INTO request_route_decisions VALUES(?,?,?,?,?,?,?,?,?)", requestID, decision.Round, decision.UpstreamID, decision.Enabled, decision.Priority, decision.Weight, decision.Reason, decision.Observed, decision.Cooldown); err != nil {
				return err
			}
		}
		for _, observation := range plan.Observations {
			raw, marshalErr := json.Marshal(observation)
			if marshalErr != nil {
				return marshalErr
			}
			if _, err := transaction.ExecContext(cleanup, "INSERT INTO route_selection_evidence VALUES(?,?,?,?)", requestID, observation.Round, observation.UpstreamID, string(raw)); err != nil {
				return err
			}
		}
		if attempt != nil {
			if _, err := transaction.ExecContext(cleanup, "INSERT INTO request_attempts(request_id,ordinal,upstream_id,upstream_name,remote_model,upstream_revision,upstream_execution_revision,candidate_execution_revision,started_at,state,error_code) VALUES(?,?,?,?,?,?,?,?,?,'dispatching','')", requestID, attempt.Ordinal, attempt.UpstreamID, attempt.UpstreamName, attempt.RemoteModel, attempt.UpstreamRevision, attempt.UpstreamExecution, attempt.CandidateExecution, attempt.Started); err != nil {
				return err
			}
		}
		return transaction.Commit()
	})
}
