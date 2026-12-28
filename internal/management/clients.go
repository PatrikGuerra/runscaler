package management

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

type ClientInfo struct {
	Name    string    `json:"name"`
	Expires time.Time `json:"expires"`
	Revoked bool      `json:"revoked"`
	Grants  Grants    `json:"grants"`
}

func (s *Store) List(ctx context.Context) ([]ClientInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT clients.name,clients.grants,tokens.expires_at,tokens.revoked_at IS NOT NULL
        FROM clients JOIN tokens ON tokens.client_id=clients.id
        WHERE tokens.rowid=(SELECT max(t.rowid) FROM tokens t WHERE t.client_id=clients.id)
        ORDER BY clients.name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	clients := []ClientInfo{}
	for rows.Next() {
		var client ClientInfo
		var grants string
		var expires int64
		if err := rows.Scan(&client.Name, &grants, &expires, &client.Revoked); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(grants), &client.Grants); err != nil {
			return nil, err
		}
		client.Expires = time.Unix(expires, 0).UTC()
		clients = append(clients, client)
	}
	return clients, rows.Err()
}

func (s *Store) Rotate(ctx context.Context, name string, expires time.Time) (string, error) {
	now := time.Now().Unix()
	if expires.Unix() <= now {
		return "", errors.New("rotation requires a future expiration")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	var id string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM clients WHERE name=?", name).Scan(&id); err != nil {
		return "", err
	}
	result, err := tx.ExecContext(ctx, "UPDATE tokens SET revoked_at=? WHERE client_id=? AND revoked_at IS NULL", now, id)
	if err != nil {
		return "", err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if count == 0 {
		return "", errors.New("cannot rotate a revoked key")
	}
	token, err := issueToken(ctx, tx, id, expires)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}
