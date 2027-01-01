package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
)

const AssistantGrantKey = "assistant_permissions_v1"
const assistantRulePrefix = "rul_assistant_"

// AssistantGrants contains only explicit selections. An empty set grants no access.
type AssistantGrants struct {
	Revision int
	Actions  map[string][]string
}

func (db *DB) AssistantGrants(ctx context.Context, owner string) (AssistantGrants, error) {
	var g AssistantGrants
	raw, err := db.GetSetting(ctx, owner, AssistantGrantKey)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &g)
	}
	return g, err
}
func (g AssistantGrants) Allows(action, account string) bool {
	return slices.Contains(g.Actions[action], account)
}

var ErrAssistantGrantsChanged = errors.New("assistant mailbox selection changed")

// SaveAssistantGrants accepts the owner's edit only while its revision and
// selected Gmail accounts still exist, including during account deletion.
func (db *DB) SaveAssistantGrants(ctx context.Context, owner string, grants AssistantGrants) error {
	tx, err := db.Write().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var revision int
	err = tx.QueryRowContext(ctx, "SELECT COALESCE(json_extract(value,'$.Revision'),0) FROM app_settings WHERE user_id=? AND key=?", owner, AssistantGrantKey).Scan(&revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if grants.Revision != revision {
		return ErrAssistantGrantsChanged
	}
	checked := map[string]bool{}
	for action, ids := range grants.Actions {
		for _, id := range ids {
			if id == "*" && (action == "apps" || action == "tokens") || checked[id] {
				continue
			}
			var owned bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE user_id=? AND id=? AND provider='gmail' AND COALESCE(is_deleting,0)=0)", owner, id).Scan(&owned); err != nil {
				return err
			}
			if !owned {
				return ErrAssistantGrantsChanged
			}
			checked[id] = true
		}
	}
	grants.Revision++
	b, err := json.Marshal(grants)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO app_settings(user_id,key,value,updated_at) VALUES(?,?,?,CURRENT_TIMESTAMP)", owner, AssistantGrantKey, string(b)); err != nil {
		return err
	}
	return tx.Commit()
}

// ForgetAssistantMailbox runs in the account deletion transaction. Reconnecting
// the same address can reuse its Kuldeep account ID and needs a new selection.
func ForgetAssistantMailbox(ctx context.Context, tx *sql.Tx, id string) error {
	var owner, raw string
	err := tx.QueryRowContext(ctx, `SELECT a.user_id,s.value FROM accounts a JOIN app_settings s ON s.user_id=a.user_id AND s.key=? WHERE a.id=? AND a.is_deleting=1`, AssistantGrantKey, id).Scan(&owner, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var grants AssistantGrants
	if err = json.Unmarshal([]byte(raw), &grants); err != nil {
		return err
	}
	for action, ids := range grants.Actions {
		grants.Actions[action] = slices.DeleteFunc(ids, func(v string) bool { return v == id })
	}
	grants.Revision++
	b, err := json.Marshal(grants)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE app_settings SET value=?,updated_at=CURRENT_TIMESTAMP WHERE user_id=? AND key=?", string(b), owner, AssistantGrantKey)
	return err
}

// AuthorizeQueuedAssistantLabel rechecks the owner's current selection when
// the sync worker is ready to send a previously queued label to Gmail.
func (db *DB) AuthorizeQueuedAssistantLabel(ctx context.Context, entry LabelMutationQueueEntry) (bool, error) {
	tx, err := db.Write().BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM app_settings s JOIN json_each(s.value,'$.Actions.rules') g WHERE s.user_id=a.user_id AND s.key=? AND g.value=a.id) FROM label_mutation_queue q JOIN accounts a ON a.id=q.account_id WHERE q.id=? AND q.account_id=? AND q.action_rule_id GLOB ?`, AssistantGrantKey, entry.ID, entry.AccountID, assistantRulePrefix+"*").Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || allowed {
		return allowed, err
	}
	if err = db.undoLabelMutationTx(ctx, tx, strconv.FormatInt(entry.ID, 10), map[string]struct{}{}); err != nil {
		return false, err
	}
	return false, tx.Commit()
}
