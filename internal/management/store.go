package management

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

type Store struct {
	db        *sql.DB
	managerID string
}

func OpenStore(ctx context.Context, path string) (*Store, error) {
	if err := validateDatabase(path); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	location := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_pragma=foreign_keys(1)&_pragma=busy_timeout(1500)&_txlock=immediate"}
	db, err := sql.Open("sqlite", location.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if err := store.initialize(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return store, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) initialize(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return errors.New("management database must be separate")
		}
		for _, statement := range []string{
			"CREATE TABLE manager (id TEXT PRIMARY KEY NOT NULL)",
			"CREATE TABLE clients (id TEXT PRIMARY KEY NOT NULL, name TEXT UNIQUE NOT NULL, grants TEXT NOT NULL)",
			`CREATE TABLE tokens (
                id TEXT PRIMARY KEY NOT NULL, client_id TEXT NOT NULL REFERENCES clients(id),
                verifier BLOB NOT NULL CHECK(length(verifier)=32), expires_at INTEGER NOT NULL, revoked_at INTEGER
            )`,
			"CREATE INDEX tokens_client ON tokens(client_id)",
			`CREATE TABLE audit (
                id INTEGER PRIMARY KEY, actor TEXT NOT NULL, request_id TEXT NOT NULL,
                operation TEXT NOT NULL, at INTEGER NOT NULL, outcome INTEGER NOT NULL
            )`,
			"PRAGMA user_version=1",
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO manager(id) VALUES (?)", uuid.NewString()); err != nil {
			return err
		}
		fallthrough
	case 1:
		if _, err := tx.ExecContext(ctx, `CREATE TRIGGER retain_audit AFTER INSERT ON audit BEGIN
			DELETE FROM audit WHERE id <= NEW.id - 4096;
		END`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA user_version=2"); err != nil {
			return err
		}
		fallthrough
	case 2:
		if _, err := tx.ExecContext(ctx, `CREATE TABLE operations (
			id TEXT PRIMARY KEY NOT NULL, actor TEXT NOT NULL REFERENCES clients(id),
			intent TEXT NOT NULL, fingerprint BLOB NOT NULL, boot TEXT NOT NULL,
			state TEXT NOT NULL, created_at INTEGER NOT NULL, UNIQUE(actor,intent)
		)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA user_version=3"); err != nil {
			return err
		}
		fallthrough
	case 3:
		if _, err := tx.ExecContext(ctx, "ALTER TABLE operations ADD COLUMN desired TEXT"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA user_version=4"); err != nil {
			return err
		}
	case 4:
	default:
		return errors.New("unsupported management schema version")
	}
	if err := tx.QueryRowContext(ctx, "SELECT id FROM manager").Scan(&s.managerID); err != nil {
		return err
	}
	if err := uuid.Validate(s.managerID); err != nil {
		return errors.New("invalid management identity")
	}
	return tx.Commit()
}
