package db

import (
	"database/sql"
	"strings"
	"time"

	"zyrouter/backend/internal/models"
)

// ProviderConnectionPatch changes selected fields of one connection. Nil fields
// stay as they are; an empty ProxyPoolID removes the proxy.
type ProviderConnectionPatch struct {
	ID          string
	IsActive    *bool
	Priority    *int
	ProxyPoolID *string
}

func (r *Repo) inTx(fn func(tx *sql.Tx) error) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateProviderConnections stores all connections or none.
func (r *Repo) CreateProviderConnections(conns []*models.ProviderConnection) error {
	now := time.Now().UTC().Format(time.RFC3339)
	return r.inTx(func(tx *sql.Tx) error {
		for _, c := range conns {
			c.CreatedAt, c.UpdatedAt = now, now
			if _, err := tx.Exec(`INSERT INTO providerConnections (id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				c.ID, c.Provider, c.AuthType, c.Name, c.Email, c.Priority, c.IsActive, c.Data, now, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// PatchProviderConnections applies all patches or none and returns how many
// connections were found. Only the named fields are written, so credentials and
// cooldown state that the router updates at the same time are kept.
func (r *Repo) PatchProviderConnections(patches []ProviderConnectionPatch) (int, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	updated := 0
	err := r.inTx(func(tx *sql.Tx) error {
		for _, p := range patches {
			set, args := []string{"updatedAt = ?"}, []any{now}
			if p.IsActive != nil {
				set, args = append(set, "isActive = ?"), append(args, *p.IsActive)
			}
			if p.Priority != nil {
				set, args = append(set, "priority = ?"), append(args, *p.Priority)
			}
			if p.ProxyPoolID != nil {
				const data = "CASE WHEN json_valid(data) THEN data ELSE '{}' END"
				if *p.ProxyPoolID == "" {
					set = append(set, "data = json_remove("+data+", '$.proxyPoolId')")
				} else {
					set, args = append(set, "data = json_set("+data+", '$.proxyPoolId', ?)"), append(args, *p.ProxyPoolID)
				}
			}
			res, err := tx.Exec("UPDATE providerConnections SET "+strings.Join(set, ", ")+" WHERE id = ?", append(args, p.ID)...)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			updated += int(n)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return updated, nil
}

// DeleteProviderConnections removes all listed connections or none.
func (r *Repo) DeleteProviderConnections(ids []string) (int, error) {
	return r.deleteByID("DELETE FROM providerConnections WHERE id = ?", ids)
}

// DeleteProxyPools removes all listed proxy pools or none.
func (r *Repo) DeleteProxyPools(ids []string) (int, error) {
	return r.deleteByID("DELETE FROM proxyPools WHERE id = ?", ids)
}

func (r *Repo) deleteByID(query string, ids []string) (int, error) {
	deleted := 0
	err := r.inTx(func(tx *sql.Tx) error {
		for _, id := range ids {
			res, err := tx.Exec(query, id)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			deleted += int(n)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}
