package latencyfixture

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"model-relay/internal/relay"
)

// SeedOwner is one tenant/key pair whose history is synthesized. The sustained
// experiment seeds at least two of them so growth is not concentrated in the
// active experiment owner.
type SeedOwner struct {
	TenantID string
	KeyID    string
	Alias    string
}

// SeedResult reports what the isolated evaluation database received.
type SeedResult struct {
	Requests      int    `json:"requests"`
	Admissions    int    `json:"admissions"`
	ChargeEntries int    `json:"charge_entries"`
	LegacyPending int    `json:"legacy_pending"`
	Period        string `json:"period"`
	Minute        string `json:"minute"`
}

// SeedHistory writes deterministic synthetic history directly into the
// isolated evaluation database. It never touches a user installation and never
// goes through the product's write path, so the load window measures reads and
// writes of live requests rather than history insertion. Rows mirror the
// product's own schema so plans and aggregates see real shapes.
func (fixture *Fixture) SeedHistory(owners []SeedOwner, count int, start time.Time) (SeedResult, error) {
	if fixture.Store == nil {
		return SeedResult{}, errors.New("controlled history store missing")
	}
	return SeedHistory(fixture.Store, owners, count, start)
}

// NewSeededStore builds a standalone seeded evaluation installation without
// starting any HTTP listener. The plan-evidence run reuses it so EXPLAIN QUERY
// PLAN is taken from the same ten-thousand-row shape as the load experiment
// even in an environment that forbids binding a port.
func NewSeededStore(root string, count int) (*relay.Store, SeedResult, error) {
	if _, err := relay.InitConsole(filepath.Join(root, "data"), filepath.Join(root, "key")); err != nil {
		return nil, SeedResult{}, errors.New("controlled plan installation failed")
	}
	opened, err := relay.Open(filepath.Join(root, "data"), filepath.Join(root, "key"))
	if err != nil {
		os.RemoveAll(root)
		return nil, SeedResult{}, err
	}
	owners := []SeedOwner{
		{TenantID: "controlled-plan-tenant", KeyID: "controlled-plan-key", Alias: "controlled-plan-alias"},
		{TenantID: "controlled-plan-neighbor", KeyID: "controlled-plan-neighbor-key", Alias: "controlled-plan-alias"},
	}
	setup := []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO tenants(id,name,active,created) VALUES(?,?,1,?)", []any{"controlled-plan-tenant", "Controlled plan tenant", "2026-01-01T00:00:00Z"}},
		{"INSERT INTO tenants(id,name,active,created) VALUES(?,?,1,?)", []any{"controlled-plan-neighbor", "Controlled plan neighbor", "2026-01-01T00:00:00Z"}},
		{"INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES(?,?,?,?,1,?)", []any{"controlled-plan-key", "plan", []byte{0x31}, "plan", "2026-01-01T00:00:00Z"}},
		{"INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES(?,?,?,?,1,?)", []any{"controlled-plan-neighbor-key", "plan2", []byte{0x32}, "plan", "2026-01-01T00:00:00Z"}},
		{"INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES(?,?,'controlled',NULL,0,1,0)", []any{"controlled-plan-key", "controlled-plan-tenant"}},
		{"INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES(?,?,'controlled',NULL,0,1,0)", []any{"controlled-plan-neighbor-key", "controlled-plan-neighbor"}},
	}
	for _, statement := range setup {
		if _, err := opened.DB.Exec(statement.sql, statement.args...); err != nil {
			opened.Close()
			os.RemoveAll(root)
			return nil, SeedResult{}, err
		}
	}
	result, err := SeedHistory(opened, owners, count, time.Now().UTC().Add(-time.Duration(count)*time.Second))
	if err != nil {
		opened.Close()
		os.RemoveAll(root)
		return nil, SeedResult{}, err
	}
	return opened, result, nil
}

// SeedHistory writes deterministic synthetic history directly into one isolated
// evaluation database store.
func SeedHistory(store *relay.Store, owners []SeedOwner, count int, start time.Time) (SeedResult, error) {
	if len(owners) == 0 || count <= 0 || store == nil {
		return SeedResult{}, errors.New("controlled history seed needs owners and rows")
	}
	result := SeedResult{}
	transaction, err := store.DB.Begin()
	if err != nil {
		return result, err
	}
	defer transaction.Rollback()
	request, err := transaction.Prepare("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,evidence_version,config_revision,model_revision,upstream_status,duration_ms,prompt_tokens,completion_tokens,total_tokens,attempts_complete) VALUES(?,?,?,?,?,0,1,?,'',1,1,1,200,50,3,4,7,1)")
	if err != nil {
		return result, err
	}
	defer request.Close()
	admission, err := transaction.Prepare("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending,revision) VALUES(?,?,?,?,?,?,0,0,0,0,1)")
	if err != nil {
		return result, err
	}
	defer admission.Close()
	price, err := transaction.Prepare("INSERT INTO request_prices(request_id,upstream_id,price_id,cost_input,cost_output,tenant_input,tenant_output,max_input,max_output) VALUES(?,1,'controlled-history-price',1000000,1000000,2000000,2000000,100,100)")
	if err != nil {
		return result, err
	}
	defer price.Close()
	charge, err := transaction.Prepare("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,1,0,?,3,4,7,14,'controlled','controlled synthetic history',0)")
	if err != nil {
		return result, err
	}
	defer charge.Close()
	legacy, err := transaction.Prepare("INSERT INTO legacy_pending(request_id,tenant_id,period,resolved) VALUES(?,?,?,0)")
	if err != nil {
		return result, err
	}
	defer legacy.Close()
	for index := 0; index < count; index++ {
		owner := owners[index%len(owners)]
		at := start.Add(time.Duration(index) * time.Second)
		stamp := at.Format(time.RFC3339Nano)
		period, minute := at.Format("2006-01"), at.Format("2006-01-02T15:04")
		result.Period, result.Minute = period, minute
		id := fmt.Sprintf("controlled-history-%06d", index)
		state := "success"
		if index%7 == 0 {
			state = "upstream_failed"
		}
		if _, err := request.Exec(id, stamp, owner.KeyID, owner.Alias, owner.Alias, state); err != nil {
			return result, err
		}
		if _, err := admission.Exec(id, owner.TenantID, owner.KeyID, period, minute, stamp); err != nil {
			return result, err
		}
		if _, err := price.Exec(id); err != nil {
			return result, err
		}
		if state == "success" {
			if _, err := charge.Exec("controlled-history-charge-"+fmt.Sprintf("%06d", index), id, period); err != nil {
				return result, err
			}
			result.ChargeEntries++
		}
		if index%997 == 0 {
			if _, err := legacy.Exec(id, owner.TenantID, period); err != nil {
				return result, err
			}
			result.LegacyPending++
		}
		result.Requests++
	}
	result.Admissions = result.Requests
	if err := transaction.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
