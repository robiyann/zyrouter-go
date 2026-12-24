package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"zyrouter/backend/internal/labels"
	"zyrouter/backend/internal/models"
)

// connectionOrder is the order in which the router uses accounts. The index
// idx_pc_order in schema.go has the same expression, so pages need no sort.
const connectionOrder = `CASE WHEN priority IS NULL THEN 999999 ELSE priority END, updatedAt DESC, id`

const connectionJSON = `CASE WHEN json_valid(data) THEN data ELSE '{}' END`

// ConnectionFilter selects accounts of one provider. With IDs set, only those
// accounts match; otherwise every account that fits Query and Status, minus
// Exclude. It lets a bulk action cover all accounts without listing them.
type ConnectionFilter struct {
	Provider string
	IDs      []string
	Query    string
	// NameBase makes the search also match names as labels.Account shows them.
	NameBase string
	Status   string // "active", "disabled", or empty for both
	Exclude  []string
}

func (f ConnectionFilter) where() (string, []any) {
	parts, args := []string{"provider = ?"}, []any{f.Provider}
	if f.IDs != nil {
		ids, _ := json.Marshal(f.IDs)
		return "provider = ? AND id IN (SELECT value FROM json_each(?))", append(args, string(ids))
	}
	switch f.Status {
	case "active":
		parts = append(parts, "isActive = 1")
	case "disabled":
		parts = append(parts, "COALESCE(isActive, 0) <> 1")
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		fields := []string{"name", "id", "email", "json_extract(" + connectionJSON + ", '$.apiKey')", "json_extract(" + connectionJSON + ", '$.baseUrl')"}
		for i := range fields {
			fields[i] += ` LIKE ? ESCAPE '\'`
			args = append(args, like)
		}
		if f.NameBase != "" {
			fields = append(fields, `replace(replace(name, provider || ' #', ? || '-'), provider, ?) LIKE ? ESCAPE '\'`)
			args = append(args, f.NameBase, f.NameBase, like)
		}
		parts = append(parts, "("+strings.Join(fields, " OR ")+")")
	}
	if len(f.Exclude) > 0 {
		ids, _ := json.Marshal(f.Exclude)
		parts = append(parts, "id NOT IN (SELECT value FROM json_each(?))")
		args = append(args, string(ids))
	}
	return strings.Join(parts, " AND "), args
}

// ListConnections returns one page in routing order. A limit of 0 returns all.
func (r *Repo) ListConnections(f ConnectionFilter, limit, offset int) ([]*models.ProviderConnection, error) {
	where, args := f.where()
	query := `SELECT id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt
		FROM providerConnections WHERE ` + where + ` ORDER BY ` + connectionOrder
	if limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	conns := []*models.ProviderConnection{}
	for rows.Next() {
		var c models.ProviderConnection
		if err := rows.Scan(&c.ID, &c.Provider, &c.AuthType, &c.Name, &c.Email, &c.Priority, &c.IsActive, &c.Data, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		conns = append(conns, &c)
	}
	return conns, rows.Err()
}

// connectionNames returns display names by account ID.
func (r *Repo) connectionNames(ids []string) map[string]string {
	names := map[string]string{}
	raw, _ := json.Marshal(ids)
	rows, err := r.db.Query("SELECT id, provider, COALESCE(NULLIF(name, ''), email, '') FROM providerConnections WHERE id IN (SELECT value FROM json_each(?))", string(raw))
	if err != nil {
		return names
	}
	defer rows.Close()
	type account struct{ id, provider, name string }
	accounts := []account{}
	for rows.Next() {
		var a account
		if rows.Scan(&a.id, &a.provider, &a.name) == nil && a.name != "" {
			accounts = append(accounts, a)
		}
	}
	_ = rows.Close()
	for _, a := range accounts {
		names[a.id] = labels.Account(a.name, a.provider, labels.AccountBase(r, a.provider))
	}
	return names
}

// CountConnections returns how many accounts match the filter.
func (r *Repo) CountConnections(f ConnectionFilter) (int, error) {
	where, args := f.where()
	var n int
	err := r.db.QueryRow("SELECT COUNT(*) FROM providerConnections WHERE "+where, args...).Scan(&n)
	return n, err
}

// ConnectionModels returns the model IDs saved on the accounts themselves:
// their default models, and the models added to them by hand.
func (r *Repo) ConnectionModels(provider string) (defaults, custom []string, err error) {
	rows, err := r.db.Query(`SELECT DISTINCT d, c FROM (
		SELECT json_extract(`+connectionJSON+`, '$.defaultModel') AS d, json_extract(`+connectionJSON+`, '$.customModels') AS c
		FROM providerConnections WHERE provider = ?) WHERE d IS NOT NULL OR c IS NOT NULL`, provider)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	defaults, custom = []string{}, []string{}
	for rows.Next() {
		var d, c sql.NullString
		if err := rows.Scan(&d, &c); err != nil {
			return nil, nil, err
		}
		if d.String != "" {
			defaults = append(defaults, d.String)
		}
		var list []string
		if json.Unmarshal([]byte(c.String), &list) == nil {
			custom = append(custom, list...)
		}
	}
	return defaults, custom, rows.Err()
}

// ConnectionImportState is what an import needs to know about the accounts a
// provider already has.
type ConnectionImportState struct {
	Keys        map[string]bool
	MaxPriority int
}

func (r *Repo) GetConnectionImportState(provider string) (*ConnectionImportState, error) {
	rows, err := r.db.Query(`SELECT json_extract(`+connectionJSON+`, '$.apiKey'), priority FROM providerConnections WHERE provider = ?`, provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	state := &ConnectionImportState{Keys: map[string]bool{}}
	for rows.Next() {
		var key sql.NullString
		var priority sql.NullInt64
		if err := rows.Scan(&key, &priority); err != nil {
			return nil, err
		}
		if k := strings.TrimSpace(key.String); k != "" {
			state.Keys[k] = true
		}
		state.MaxPriority = max(state.MaxPriority, int(priority.Int64))
	}
	return state, rows.Err()
}

// MaxConnectionPriority returns the highest priority number in use, or 0.
func (r *Repo) MaxConnectionPriority(provider string) (int, error) {
	var n int
	err := r.db.QueryRow("SELECT COALESCE(MAX(priority), 0) FROM providerConnections WHERE provider = ?", provider).Scan(&n)
	return max(n, 0), err
}

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// numberedPrefixes lists what can precede the number in a name shown as
// "<base>-N". It includes the form older versions stored, see labels.Account.
func (r *Repo) numberedPrefixes(provider, base string) []string {
	prefixes := []string{base + "-"}
	if base == labels.AccountBase(r, provider) {
		prefixes = append(prefixes, provider+" #")
	}
	return prefixes
}

// maxNameNumber returns the highest number that follows one of the prefixes.
func maxNameNumber(q querier, provider string, prefixes []string, skip map[string]bool) (int, error) {
	highest := 0
	for _, prefix := range prefixes {
		rows, err := q.Query("SELECT id, name FROM providerConnections WHERE provider = ? AND substr(name, 1, length(?)) = ?", provider, prefix, prefix)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				_ = rows.Close()
				return 0, err
			}
			if n, err := strconv.Atoi(name[len(prefix):]); err == nil && !skip[id] {
				highest = max(highest, n)
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return 0, err
		}
	}
	return highest, nil
}

// MaxConnectionNameNumber returns the highest N among accounts shown as "<base>-N".
func (r *Repo) MaxConnectionNameNumber(provider, base string) (int, error) {
	return maxNameNumber(r.db, provider, r.numberedPrefixes(provider, base), nil)
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// SetConnectionsActive enables or disables every matching account.
func (r *Repo) SetConnectionsActive(f ConnectionFilter, active bool) (int, error) {
	where, args := f.where()
	return r.execCount("UPDATE providerConnections SET isActive = ?, updatedAt = ? WHERE "+where, append([]any{active, now()}, args...)...)
}

// DeleteConnections removes every matching account.
func (r *Repo) DeleteConnections(f ConnectionFilter) (int, error) {
	where, args := f.where()
	return r.execCount("DELETE FROM providerConnections WHERE "+where, args...)
}

func (r *Repo) execCount(query string, args ...any) (int, error) {
	res, err := r.db.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// AssignConnectionProxies gives the matching accounts the listed proxies in
// turn. An empty list removes the proxy.
func (r *Repo) AssignConnectionProxies(f ConnectionFilter, poolIDs []string) (int, error) {
	return r.updateEach(f, func(tx *sql.Tx, conns []connectionRef) (int, error) {
		if len(poolIDs) == 0 {
			return execEach(tx, conns, "UPDATE providerConnections SET data = json_remove("+connectionJSON+", '$.proxyPoolId'), updatedAt = ? WHERE id = ?",
				func(int, connectionRef) []any { return []any{now()} })
		}
		return execEach(tx, conns, "UPDATE providerConnections SET data = json_set("+connectionJSON+", '$.proxyPoolId', ?), updatedAt = ? WHERE id = ?",
			func(i int, _ connectionRef) []any { return []any{poolIDs[i%len(poolIDs)], now()} })
	})
}

// RenameConnections names the matching accounts "<base>-1", "<base>-2", and so
// on, in routing order. Accounts with an email keep their name, and numbers
// used by accounts outside the selection are not reused.
func (r *Repo) RenameConnections(f ConnectionFilter, base string) (int, error) {
	prefixes := r.numberedPrefixes(f.Provider, base)
	return r.updateEach(f, func(tx *sql.Tx, conns []connectionRef) (int, error) {
		selected := make(map[string]bool, len(conns))
		targets := conns[:0]
		for _, c := range conns {
			if c.email == "" {
				selected[c.id] = true
				targets = append(targets, c)
			}
		}
		start, err := maxNameNumber(tx, f.Provider, prefixes, selected)
		if err != nil {
			return 0, err
		}
		// updatedAt stays, since it decides the order of equal priorities.
		return execEach(tx, targets, "UPDATE providerConnections SET name = ? WHERE id = ?",
			func(i int, _ connectionRef) []any { return []any{base + "-" + strconv.Itoa(start+i+1)} })
	})
}

// ErrConnectionNotFound is returned when the account to move does not exist.
var ErrConnectionNotFound = errors.New("account not found")

// MoveConnection moves one account to the "top", or one place "up" or "down".
// Priorities that differ from the new position are rewritten, so ties and gaps
// cannot scramble the order.
func (r *Repo) MoveConnection(provider, id, position string) error {
	_, err := r.updateEach(ConnectionFilter{Provider: provider}, func(tx *sql.Tx, conns []connectionRef) (int, error) {
		from := -1
		for i, c := range conns {
			if c.id == id {
				from = i
				break
			}
		}
		if from < 0 {
			return 0, ErrConnectionNotFound
		}
		to := map[string]int{"top": 0, "up": max(from-1, 0), "down": min(from+1, len(conns)-1)}[position]
		moved := conns[from]
		if to < from {
			copy(conns[to+1:from+1], conns[to:from])
		} else {
			copy(conns[from:to], conns[from+1:to+1])
		}
		conns[to] = moved
		changed, priorities := []connectionRef{}, []int{}
		for i, c := range conns {
			if c.priority != i+1 {
				changed, priorities = append(changed, c), append(priorities, i+1)
			}
		}
		return execEach(tx, changed, "UPDATE providerConnections SET priority = ? WHERE id = ?",
			func(i int, _ connectionRef) []any { return []any{priorities[i]} })
	})
	return err
}

type connectionRef struct {
	id, email string
	priority  int
}

// updateEach loads the matching accounts in routing order and runs fn in the
// same transaction.
func (r *Repo) updateEach(f ConnectionFilter, fn func(*sql.Tx, []connectionRef) (int, error)) (int, error) {
	updated := 0
	err := r.inTx(func(tx *sql.Tx) error {
		where, args := f.where()
		rows, err := tx.Query("SELECT id, COALESCE(email, ''), COALESCE(priority, 0) FROM providerConnections WHERE "+where+" ORDER BY "+connectionOrder, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		conns := []connectionRef{}
		for rows.Next() {
			var c connectionRef
			if err := rows.Scan(&c.id, &c.email, &c.priority); err != nil {
				return err
			}
			conns = append(conns, c)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		_ = rows.Close()
		updated, err = fn(tx, conns)
		return err
	})
	if err != nil {
		return 0, err
	}
	return updated, nil
}

func execEach(tx *sql.Tx, conns []connectionRef, query string, args func(int, connectionRef) []any) (int, error) {
	stmt, err := tx.Prepare(query)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	for i, c := range conns {
		if _, err := stmt.Exec(append(args(i, c), c.id)...); err != nil {
			return 0, err
		}
	}
	return len(conns), nil
}
