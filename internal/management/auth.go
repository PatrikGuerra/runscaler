package management

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

var errUnauthorized = errors.New("invalid management credential")

type Client struct {
	ID     string
	Grants Grants
}

func (s *Store) Issue(ctx context.Context, name string, expires time.Time, grants Grants) (string, error) {
	if strings.TrimSpace(name) == "" || len(name) > 128 || expires.Unix() <= time.Now().Unix() {
		return "", errors.New("client requires a name and future expiration")
	}
	if err := grants.validate(); err != nil {
		return "", err
	}
	data, err := json.Marshal(grants)
	if err != nil {
		return "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	id := uuid.NewString()
	if _, err := tx.ExecContext(ctx, "INSERT INTO clients(id,name,grants) VALUES(?,?,?)", id, name, string(data)); err != nil {
		return "", err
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

func issueToken(ctx context.Context, tx *sql.Tx, clientID string, expires time.Time) (string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	id := uuid.NewString()
	token := id + "." + base64.RawURLEncoding.EncodeToString(secret[:])
	verifier := sha256.Sum256([]byte(token))
	_, err := tx.ExecContext(ctx, "INSERT INTO tokens(id,client_id,verifier,expires_at) VALUES(?,?,?,?)", id, clientID, verifier[:], expires.Unix())
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) Revoke(ctx context.Context, name string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE tokens SET revoked_at=?
        WHERE client_id=(SELECT id FROM clients WHERE name=?) AND revoked_at IS NULL`, time.Now().Unix(), name)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("no active key for client")
	}
	return nil
}

func (s *Store) authenticate(r *http.Request) (Client, error) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return Client{}, errUnauthorized
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(token) != 80 || token[36] != '.' {
		return Client{}, errUnauthorized
	}
	var client Client
	var verifier []byte
	var grants string
	var expiry int64
	err := s.db.QueryRowContext(r.Context(), `SELECT clients.id,clients.grants,tokens.verifier,tokens.expires_at
        FROM tokens JOIN clients ON clients.id=tokens.client_id
        WHERE tokens.id=? AND tokens.revoked_at IS NULL`, token[:36]).Scan(&client.ID, &grants, &verifier, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return Client{}, errUnauthorized
	}
	if err != nil {
		return Client{}, err
	}
	digest := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(verifier, digest[:]) != 1 || expiry <= time.Now().Unix() {
		return Client{}, errUnauthorized
	}
	if err := json.Unmarshal([]byte(grants), &client.Grants); err != nil {
		return Client{}, err
	}
	if err := client.Grants.validate(); err != nil {
		return Client{}, err
	}
	return client, nil
}
