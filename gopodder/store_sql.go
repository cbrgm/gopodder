package gopodder

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/cbrgm/gopodder/gopodder/pggen"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// SQLite runs the same sqlc-generated postgres queries and schema. It accepts
// the $N placeholders and the BIGINT columns as they are.
//
// schema is the frozen baseline. Every later change is a file in migrations.
//
//go:embed pggen/schema.sql
var schema string

const migrationDir = "pggen/migrations"

//go:embed pggen/migrations/*.sql
var migrationFS embed.FS

// settingSchemaVersion counts the migrations already applied to the database.
const settingSchemaVersion = "schema_version"

type SQLStore struct {
	db      *sql.DB
	queries *pggen.Queries
}

func NewSQLiteStore(path string) (*SQLStore, error) {
	db, err := sql.Open("sqlite", path+"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON")
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	db.SetMaxOpenConns(1)
	return newSQLStore(db)
}

func NewPostgresStore(dsn string) (*SQLStore, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connecting to database: %w", err)
	}
	return newSQLStore(db)
}

func newSQLStore(db *sql.DB) (*SQLStore, error) {
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("running migrations: %w", err)
	}
	return &SQLStore{db: db, queries: pggen.New(db)}, nil
}

// migrate brings the database to the current schema. A database without a
// recorded version gets the baseline first, which changes nothing on installs
// that predate versioning. Then each migration newer than the recorded version
// runs once, in file name order, in its own transaction.
//
// shortcut: no lock, two instances starting on one empty or outdated database
// at the same time can collide. Add an advisory lock when running replicas.
func migrate(db *sql.DB) error {
	ctx := context.Background()
	queries := pggen.New(db)

	// The version lives in settings, so that table must exist before it is read.
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS settings (key TEXT NOT NULL PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		return err
	}
	version := 0
	switch raw, err := queries.GetSetting(ctx, settingSchemaVersion); {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := db.ExecContext(ctx, schema); err != nil {
			return fmt.Errorf("baseline schema: %w", err)
		}
	case err != nil:
		return err
	default:
		if version, err = strconv.Atoi(raw); err != nil {
			return fmt.Errorf("invalid %s %q", settingSchemaVersion, raw)
		}
	}

	entries, err := migrationFS.ReadDir(migrationDir)
	if err != nil {
		return err
	}
	if version > len(entries) {
		return fmt.Errorf("database has schema version %d, this binary only knows %d: it was written by a newer release", version, len(entries))
	}
	for i, entry := range entries[version:] {
		if err := applyMigration(ctx, db, entry.Name(), version+i+1); err != nil {
			return fmt.Errorf("%s: %w", entry.Name(), err)
		}
	}
	return nil
}

func applyMigration(ctx context.Context, db *sql.DB, name string, version int) error {
	stmts, err := migrationFS.ReadFile(migrationDir + "/" + name)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, string(stmts)); err != nil {
		return err
	}
	if err := pggen.New(tx).UpsertSetting(ctx, pggen.UpsertSettingParams{
		Key:   settingSchemaVersion,
		Value: strconv.Itoa(version),
	}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *SQLStore) Close() error {
	return s.db.Close()
}

// Accounts

func (s *SQLStore) GetAccount(ctx context.Context, username string) (*Account, error) {
	row, err := s.queries.GetAccountByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	return &Account{
		ID:        row.ID,
		Username:  row.Username,
		PWHash:    row.Pwhash,
		Role:      row.Role,
		SessionID: nullStringPtr(row.SessionID),
	}, nil
}

func (s *SQLStore) GetAccountByID(ctx context.Context, id string) (*Account, error) {
	row, err := s.queries.GetAccountByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &Account{
		ID:        row.ID,
		Username:  row.Username,
		PWHash:    row.Pwhash,
		Role:      row.Role,
		SessionID: nullStringPtr(row.SessionID),
	}, nil
}

func (s *SQLStore) CreateAccount(ctx context.Context, id, username, pwhash, role string, createdAt time.Time) error {
	return s.queries.CreateAccount(ctx, pggen.CreateAccountParams{
		ID:        id,
		Username:  username,
		Pwhash:    pwhash,
		Role:      role,
		CreatedAt: createdAt.Unix(),
	})
}

func (s *SQLStore) UpdateAccountSession(ctx context.Context, id string, sessionID *string, now time.Time) error {
	var sessionCreated sql.NullInt64
	if sessionID != nil {
		sessionCreated = sql.NullInt64{Int64: now.Unix(), Valid: true}
	}
	return s.queries.UpdateAccountSession(ctx, pggen.UpdateAccountSessionParams{
		SessionID:      ptrToNullString(sessionID),
		SessionCreated: sessionCreated,
		ID:             id,
	})
}

func (s *SQLStore) UpdateAccountLastLogin(ctx context.Context, id string, t time.Time) error {
	return s.queries.UpdateAccountLastLogin(ctx, pggen.UpdateAccountLastLoginParams{
		LastLogin: sql.NullInt64{Int64: t.Unix(), Valid: true},
		ID:        id,
	})
}

func (s *SQLStore) GetAccountBySession(ctx context.Context, sessionID string) (*Account, error) {
	row, err := s.queries.GetAccountBySession(ctx, sql.NullString{String: sessionID, Valid: true})
	if err != nil {
		return nil, err
	}
	return &Account{
		ID:             row.ID,
		Username:       row.Username,
		PWHash:         row.Pwhash,
		Role:           row.Role,
		SessionID:      nullStringPtr(row.SessionID),
		SessionCreated: nullInt64ToTime(row.SessionCreated),
	}, nil
}

func (s *SQLStore) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.queries.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	accounts := make([]Account, 0, len(rows))
	for _, row := range rows {
		acct := Account{
			ID:        row.ID,
			Username:  row.Username,
			Role:      row.Role,
			CreatedAt: time.Unix(row.CreatedAt, 0),
			UserCount: row.UserCount,
		}
		if row.LastLogin.Valid {
			acct.LastLogin = new(time.Unix(row.LastLogin.Int64, 0))
		}
		if v := toInt64(row.LastActivity); v != 0 {
			acct.LastActivity = new(time.Unix(v, 0))
		}
		accounts = append(accounts, acct)
	}
	return accounts, nil
}

// DeleteAccount is all or nothing: a failure leaves the account and everything
// that belongs to it in place.
func (s *SQLStore) DeleteAccount(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	q := s.queries.WithTx(tx)
	users, err := q.ListUsersByAccount(ctx, id)
	if err != nil {
		return err
	}
	for _, u := range users {
		if err := deleteUser(ctx, q, u.Username); err != nil {
			return err
		}
	}
	if err := q.DeleteAPIKeysByAccount(ctx, id); err != nil {
		return err
	}
	if err := q.DeleteAccount(ctx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) ListInactiveAccounts(ctx context.Context, cutoff int64) ([]Account, error) {
	rows, err := s.queries.ListInactiveAccounts(ctx, sql.NullInt64{Int64: cutoff, Valid: true})
	if err != nil {
		return nil, err
	}
	accounts := make([]Account, 0, len(rows))
	for _, row := range rows {
		accounts = append(accounts, Account{
			ID:        row.ID,
			Username:  row.Username,
			Role:      row.Role,
			CreatedAt: time.Unix(row.CreatedAt, 0),
		})
	}
	return accounts, nil
}

func (s *SQLStore) CountAccounts(ctx context.Context) (int64, error) {
	return s.queries.CountAccounts(ctx)
}

func (s *SQLStore) UpdateAccountUsername(ctx context.Context, id, username string) error {
	return s.queries.UpdateAccountUsername(ctx, pggen.UpdateAccountUsernameParams{
		Username: username,
		ID:       id,
	})
}

func (s *SQLStore) UpdateAccountPassword(ctx context.Context, id, pwhash string) error {
	return s.queries.UpdateAccountPassword(ctx, pggen.UpdateAccountPasswordParams{
		Pwhash: pwhash,
		ID:     id,
	})
}

func (s *SQLStore) UpdateAccountRole(ctx context.Context, id, role string) error {
	return s.queries.UpdateAccountRole(ctx, pggen.UpdateAccountRoleParams{
		Role: role,
		ID:   id,
	})
}

// Users

func (s *SQLStore) GetUser(ctx context.Context, username string) (*User, error) {
	row, err := s.queries.GetUser(ctx, username)
	if err != nil {
		return nil, err
	}
	return &User{
		Username:     row.Username,
		PWHash:       row.Pwhash,
		AccountID:    row.AccountID,
		LastActivity: nullInt64ToTime(row.LastActivity),
		ShareToken:   nullStringPtr(row.ShareToken),
	}, nil
}

func (s *SQLStore) CreateUser(ctx context.Context, username, pwhash, accountID string) error {
	return s.queries.CreateUser(ctx, pggen.CreateUserParams{
		Username:  username,
		Pwhash:    pwhash,
		AccountID: accountID,
	})
}

// UpdateUserPassword also ends every session of the user, so a stolen
// session does not survive the password change.
func (s *SQLStore) UpdateUserPassword(ctx context.Context, username, pwhash string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	q := s.queries.WithTx(tx)
	if err := q.UpdateUserPassword(ctx, pggen.UpdateUserPasswordParams{
		Pwhash:   pwhash,
		Username: username,
	}); err != nil {
		return err
	}
	if err := q.DeleteUserSessionsByUser(ctx, username); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) UpdateUserLastActivity(ctx context.Context, username string, t time.Time) error {
	return s.queries.UpdateUserLastActivity(ctx, pggen.UpdateUserLastActivityParams{
		LastActivity: sql.NullInt64{Int64: t.Unix(), Valid: true},
		Username:     username,
	})
}

func (s *SQLStore) CreateUserSession(ctx context.Context, username, sessionID string, now time.Time) error {
	return s.queries.CreateUserSession(ctx, pggen.CreateUserSessionParams{
		ID:       sessionID,
		Username: username,
		Created:  now.Unix(),
	})
}

func (s *SQLStore) DeleteUserSession(ctx context.Context, sessionID string) error {
	return s.queries.DeleteUserSession(ctx, sessionID)
}

func (s *SQLStore) DeleteUserSessionsOlderThan(ctx context.Context, cutoff int64) error {
	return s.queries.DeleteUserSessionsOlderThan(ctx, cutoff)
}

func (s *SQLStore) GetUserBySession(ctx context.Context, sessionID string) (*User, error) {
	row, err := s.queries.GetUserBySession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return &User{
		Username:       row.Username,
		PWHash:         row.Pwhash,
		SessionCreated: new(time.Unix(row.SessionCreated, 0)),
		AccountID:      row.AccountID,
		LastActivity:   nullInt64ToTime(row.LastActivity),
	}, nil
}

func (s *SQLStore) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.queries.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	users := make([]User, 0, len(rows))
	for _, row := range rows {
		users = append(users, User{
			Username:  row.Username,
			AccountID: row.AccountID,
		})
	}
	return users, nil
}

func (s *SQLStore) ListUsersByAccount(ctx context.Context, accountID string) ([]User, error) {
	rows, err := s.queries.ListUsersByAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	users := make([]User, 0, len(rows))
	for _, row := range rows {
		u := User{
			Username:  row.Username,
			AccountID: row.AccountID,
		}
		if row.LastActivity.Valid {
			u.LastActivity = new(time.Unix(row.LastActivity.Int64, 0))
		}
		users = append(users, u)
	}
	return users, nil
}

func (s *SQLStore) ListUsersByAccountWithStats(ctx context.Context, accountID string) ([]UserWithStats, error) {
	rows, err := s.queries.ListUsersByAccountWithStats(ctx, accountID)
	if err != nil {
		return nil, err
	}
	users := make([]UserWithStats, 0, len(rows))
	for _, row := range rows {
		users = append(users, UserWithStats{
			Username:      row.Username,
			AccountID:     row.AccountID,
			LastActivity:  nullInt64ToTime(row.LastActivity),
			Devices:       row.DeviceCount,
			Subscriptions: row.SubscriptionCount,
		})
	}
	return users, nil
}

// DeleteUser is all or nothing. The user's data is keyed by username only, so
// rows left behind would be inherited by the next user taking that name.
func (s *SQLStore) DeleteUser(ctx context.Context, username string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := deleteUser(ctx, s.queries.WithTx(tx), username); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteUser removes a user and its data. Sessions go with the user row.
func deleteUser(ctx context.Context, q *pggen.Queries, username string) error {
	if err := q.DeleteAllUserEpisodes(ctx, username); err != nil {
		return err
	}
	if err := q.DeleteAllUserSubscriptions(ctx, username); err != nil {
		return err
	}
	if err := q.DeleteAllUserDevices(ctx, username); err != nil {
		return err
	}
	return q.DeleteUser(ctx, username)
}

func (s *SQLStore) DeleteUsersByAccount(ctx context.Context, accountID string) error {
	return s.queries.DeleteUsersByAccount(ctx, accountID)
}

func (s *SQLStore) SetUserShareToken(ctx context.Context, username string, token *string) error {
	return s.queries.UpdateUserShareToken(ctx, pggen.UpdateUserShareTokenParams{
		ShareToken: ptrToNullString(token),
		Username:   username,
	})
}

func (s *SQLStore) GetUserByShareToken(ctx context.Context, token string) (*User, error) {
	row, err := s.queries.GetUserByShareToken(ctx, sql.NullString{String: token, Valid: true})
	if err != nil {
		return nil, err
	}
	return &User{
		Username:   row.Username,
		AccountID:  row.AccountID,
		ShareToken: nullStringPtr(row.ShareToken),
	}, nil
}

// Devices

func (s *SQLStore) ListDevices(ctx context.Context, username string) ([]Device, error) {
	rows, err := s.queries.ListDevices(ctx, username)
	if err != nil {
		return nil, err
	}
	devices := make([]Device, 0, len(rows))
	for _, row := range rows {
		d := Device{
			ID:      row.ID,
			Caption: nullStringVal(row.Caption),
			Type:    row.Type,
		}
		if row.LastActivity.Valid {
			d.LastActivity = new(time.Unix(row.LastActivity.Int64, 0))
		}
		devices = append(devices, d)
	}
	return devices, nil
}

func (s *SQLStore) UpsertDevice(ctx context.Context, username, deviceID string, dev DeviceUpdate) error {
	if err := s.queries.CreateDevice(ctx, pggen.CreateDeviceParams{
		ID:       deviceID,
		Username: username,
		Caption:  ptrToNullString(dev.Caption),
		Type:     ptrStringOr(dev.Type, "other"),
	}); err != nil {
		return err
	}

	if dev.Caption != nil {
		if err := s.queries.UpdateDeviceCaption(ctx, pggen.UpdateDeviceCaptionParams{
			Caption:  ptrToNullString(dev.Caption),
			ID:       deviceID,
			Username: username,
		}); err != nil {
			return err
		}
	}
	if dev.Type != nil {
		if err := s.queries.UpdateDeviceType(ctx, pggen.UpdateDeviceTypeParams{
			Type:     *dev.Type,
			ID:       deviceID,
			Username: username,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLStore) UpdateDeviceLastActivity(ctx context.Context, username, deviceID string, t time.Time) error {
	return s.queries.UpdateDeviceLastActivity(ctx, pggen.UpdateDeviceLastActivityParams{
		LastActivity: sql.NullInt64{Int64: t.Unix(), Valid: true},
		ID:           deviceID,
		Username:     username,
	})
}

func (s *SQLStore) DeleteDevice(ctx context.Context, username, deviceID string) error {
	return s.queries.DeleteDevice(ctx, pggen.DeleteDeviceParams{
		ID:       deviceID,
		Username: username,
	})
}

// Subscriptions

func (s *SQLStore) GetSubscriptions(ctx context.Context, username string) ([]string, error) {
	return s.queries.GetSubscriptions(ctx, username)
}

func (s *SQLStore) GetSubscriptionChanges(ctx context.Context, username string, since int64) (*SubscriptionChanges, error) {
	rows, err := s.queries.GetSubscriptionsSince(ctx, pggen.GetSubscriptionsSinceParams{
		Username: username,
		Created:  since,
		Deleted:  sql.NullInt64{Int64: since, Valid: true},
	})
	if err != nil {
		return nil, err
	}

	changes := &SubscriptionChanges{}
	for _, row := range rows {
		if row.IsDeleted == 1 {
			changes.Remove = append(changes.Remove, row.Url)
		} else {
			changes.Add = append(changes.Add, row.Url)
		}
	}
	return changes, nil
}

func (s *SQLStore) UpdateSubscriptions(ctx context.Context, username string, add, remove []string, timestamp int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.applySubscriptionChanges(ctx, s.queries.WithTx(tx), username, add, remove, timestamp); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) ReplaceSubscriptions(ctx context.Context, username string, desired []string, timestamp int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	q := s.queries.WithTx(tx)

	existing, err := q.GetSubscriptions(ctx, username)
	if err != nil {
		return err
	}

	add, remove := diffSubscriptions(existing, desired)
	for _, url := range add {
		_ = q.ReactivateSubscription(ctx, pggen.ReactivateSubscriptionParams{
			Created: timestamp, Username: username, Url: url,
		})
	}
	if err := s.applySubscriptionChanges(ctx, q, username, add, remove, timestamp); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) applySubscriptionChanges(ctx context.Context, q *pggen.Queries, username string, add, remove []string, timestamp int64) error {
	for _, url := range add {
		if err := q.AddSubscription(ctx, pggen.AddSubscriptionParams{
			Username: username,
			Url:      url,
			Created:  timestamp,
		}); err != nil {
			return err
		}
	}
	for _, url := range remove {
		if err := q.DeleteSubscription(ctx, pggen.DeleteSubscriptionParams{
			Deleted:  sql.NullInt64{Int64: timestamp, Valid: true},
			Username: username,
			Url:      url,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLStore) ReactivateSubscription(ctx context.Context, username, url string, timestamp int64) error {
	return s.queries.ReactivateSubscription(ctx, pggen.ReactivateSubscriptionParams{
		Created:  timestamp,
		Username: username,
		Url:      url,
	})
}

// Episodes

func (s *SQLStore) GetEpisodes(ctx context.Context, params EpisodeQuery) ([]Episode, error) {
	switch {
	case params.Podcast != nil && params.Device != nil:
		rows, err := s.queries.GetEpisodesByPodcastAndDevice(ctx, pggen.GetEpisodesByPodcastAndDeviceParams{
			Username: params.Username,
			Podcast:  *params.Podcast,
			Device:   sql.NullString{String: *params.Device, Valid: true},
			Modified: params.Since,
		})
		if err != nil {
			return nil, err
		}
		eps := make([]Episode, 0, len(rows))
		for _, r := range rows {
			eps = append(eps, toEpisode(r.Device, r.Podcast, r.Episode, r.Timestamp, r.Guid, r.Action, r.Started, r.Position, r.Total))
		}
		return eps, nil

	case params.Podcast != nil:
		rows, err := s.queries.GetEpisodesByPodcast(ctx, pggen.GetEpisodesByPodcastParams{
			Username: params.Username,
			Podcast:  *params.Podcast,
			Modified: params.Since,
		})
		if err != nil {
			return nil, err
		}
		eps := make([]Episode, 0, len(rows))
		for _, r := range rows {
			eps = append(eps, toEpisode(r.Device, r.Podcast, r.Episode, r.Timestamp, r.Guid, r.Action, r.Started, r.Position, r.Total))
		}
		return eps, nil

	case params.Device != nil:
		rows, err := s.queries.GetEpisodesByDevice(ctx, pggen.GetEpisodesByDeviceParams{
			Username: params.Username,
			Device:   sql.NullString{String: *params.Device, Valid: true},
			Modified: params.Since,
		})
		if err != nil {
			return nil, err
		}
		eps := make([]Episode, 0, len(rows))
		for _, r := range rows {
			eps = append(eps, toEpisode(r.Device, r.Podcast, r.Episode, r.Timestamp, r.Guid, r.Action, r.Started, r.Position, r.Total))
		}
		return eps, nil

	default:
		rows, err := s.queries.GetEpisodes(ctx, pggen.GetEpisodesParams{
			Username: params.Username,
			Modified: params.Since,
		})
		if err != nil {
			return nil, err
		}
		eps := make([]Episode, 0, len(rows))
		for _, r := range rows {
			eps = append(eps, toEpisode(r.Device, r.Podcast, r.Episode, r.Timestamp, r.Guid, r.Action, r.Started, r.Position, r.Total))
		}
		return eps, nil
	}
}

func (s *SQLStore) UpdateEpisodes(ctx context.Context, username string, episodes []Episode, timestamp int64) error {
	for i := 0; i < len(episodes); i += episodeBatchSize {
		end := min(i+episodeBatchSize, len(episodes))
		if err := s.upsertEpisodeBatch(ctx, username, episodes[i:end], timestamp); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLStore) upsertEpisodeBatch(ctx context.Context, username string, episodes []Episode, timestamp int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	q := s.queries.WithTx(tx)

	for _, ep := range episodes {
		if err := q.UpsertEpisode(ctx, pggen.UpsertEpisodeParams{
			Username:    username,
			Device:      ptrToNullString(ep.Device),
			Podcast:     ep.Podcast,
			Episode:     ep.Episode,
			Timestamp:   isoTimestampToNullInt64(ep.Timestamp),
			Guid:        ptrToNullString(ep.GUID),
			Action:      ep.Action,
			Started:     ptrToNullInt64(ep.Started),
			Position:    ptrToNullInt64(ep.Position),
			Total:       ptrToNullInt64(ep.Total),
			Modified:    timestamp,
			ContentHash: episodeHash(ep),
		}); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *SQLStore) DeleteEpisodesOlderThan(ctx context.Context, cutoff int64) (int64, error) {
	result, err := s.queries.DeleteEpisodesOlderThan(ctx, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return n, nil
}

// API Keys

func (s *SQLStore) CreateAPIKey(ctx context.Context, key APIKey) error {
	return s.queries.CreateAPIKey(ctx, pggen.CreateAPIKeyParams{
		ID:        key.ID,
		AccountID: key.AccountID,
		Name:      key.Name,
		Prefix:    key.Prefix,
		Hash:      key.Hash,
		Role:      key.Role,
		CreatedAt: key.CreatedAt.Unix(),
	})
}

func (s *SQLStore) ListAPIKeysByAccount(ctx context.Context, accountID string) ([]APIKey, error) {
	rows, err := s.queries.ListAPIKeysByAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	keys := make([]APIKey, 0, len(rows))
	for _, row := range rows {
		k := APIKey{
			ID:        row.ID,
			AccountID: row.AccountID,
			Name:      row.Name,
			Prefix:    row.Prefix,
			Role:      row.Role,
			CreatedAt: time.Unix(row.CreatedAt, 0),
			LastUsed:  nullInt64ToTime(row.LastUsed),
		}
		keys = append(keys, k)
	}
	return keys, nil
}

func (s *SQLStore) GetAPIKeysByPrefix(ctx context.Context, prefix string) ([]APIKey, error) {
	rows, err := s.queries.GetAPIKeysByPrefix(ctx, prefix)
	if err != nil {
		return nil, err
	}
	keys := make([]APIKey, 0, len(rows))
	for _, row := range rows {
		k := APIKey{
			ID:        row.ID,
			AccountID: row.AccountID,
			Name:      row.Name,
			Prefix:    row.Prefix,
			Hash:      row.Hash,
			Role:      row.Role,
			CreatedAt: time.Unix(row.CreatedAt, 0),
			LastUsed:  nullInt64ToTime(row.LastUsed),
		}
		keys = append(keys, k)
	}
	return keys, nil
}

func (s *SQLStore) DeleteAPIKey(ctx context.Context, id, accountID string) error {
	return s.queries.DeleteAPIKey(ctx, pggen.DeleteAPIKeyParams{
		ID:        id,
		AccountID: accountID,
	})
}

func (s *SQLStore) UpdateAPIKeyLastUsed(ctx context.Context, id string, t time.Time) error {
	return s.queries.UpdateAPIKeyLastUsed(ctx, pggen.UpdateAPIKeyLastUsedParams{
		LastUsed: sql.NullInt64{Int64: t.Unix(), Valid: true},
		ID:       id,
	})
}

func (s *SQLStore) CountAPIKeysByAccount(ctx context.Context, accountID string) (int64, error) {
	return s.queries.CountAPIKeysByAccount(ctx, accountID)
}

// Stats

func (s *SQLStore) GetStats(ctx context.Context) (Stats, error) {
	accounts, err := s.queries.CountAccounts(ctx)
	if err != nil {
		return Stats{}, err
	}
	users, err := s.queries.CountUsers(ctx)
	if err != nil {
		return Stats{}, err
	}
	devices, err := s.queries.CountDevices(ctx)
	if err != nil {
		return Stats{}, err
	}
	subs, err := s.queries.CountActiveSubscriptions(ctx)
	if err != nil {
		return Stats{}, err
	}
	episodes, err := s.queries.CountEpisodes(ctx)
	if err != nil {
		return Stats{}, err
	}
	return Stats{
		Accounts:      accounts,
		Users:         users,
		Devices:       devices,
		Subscriptions: subs,
		Episodes:      episodes,
	}, nil
}

// Settings

func (s *SQLStore) GetSetting(ctx context.Context, key string) (string, error) {
	return s.queries.GetSetting(ctx, key)
}

func (s *SQLStore) SetSetting(ctx context.Context, key, value string) error {
	return s.queries.UpsertSetting(ctx, pggen.UpsertSettingParams{
		Key:   key,
		Value: value,
	})
}
