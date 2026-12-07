package gopodder

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"uuid"
)

const (
	isoFormat        = "2006-01-02T15:04:05"
	episodeBatchSize = 500
)

func toEpisode(device sql.NullString, podcast, episode string, ts sql.NullInt64, guid sql.NullString, action string, started, position, total sql.NullInt64) Episode {
	return Episode{
		Podcast:   podcast,
		Episode:   episode,
		Device:    nullStringPtr(device),
		Timestamp: nullInt64ToISO(ts),
		GUID:      nullStringPtr(guid),
		Action:    action,
		Started:   nullInt64Ptr(started),
		Position:  nullInt64Ptr(position),
		Total:     nullInt64Ptr(total),
	}
}

func episodeHash(ep Episode) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "a=%s;", ep.Action)
	if ep.Started != nil {
		_, _ = fmt.Fprintf(h, "s=%d;", *ep.Started)
	}
	if ep.Position != nil {
		_, _ = fmt.Fprintf(h, "p=%d;", *ep.Position)
	}
	if ep.Total != nil {
		_, _ = fmt.Fprintf(h, "t=%d;", *ep.Total)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func nullStringPtr(ns sql.NullString) *string {
	if ns.Valid {
		return &ns.String
	}
	return nil
}

func nullStringVal(ns sql.NullString) string {
	if ns.Valid {
		return ns.String
	}
	return ""
}

func nullInt64Ptr(ni sql.NullInt64) *int64 {
	if ni.Valid {
		return &ni.Int64
	}
	return nil
}

func nullInt64ToTime(ni sql.NullInt64) *time.Time {
	if !ni.Valid {
		return nil
	}
	return new(time.Unix(ni.Int64, 0))
}

func nullInt64ToISO(ni sql.NullInt64) *string {
	if !ni.Valid {
		return nil
	}
	return new(time.Unix(ni.Int64, 0).UTC().Format(isoFormat))
}

func ptrToNullString(s *string) sql.NullString {
	if s != nil {
		return sql.NullString{String: *s, Valid: true}
	}
	return sql.NullString{}
}

func ptrToNullInt64(i *int64) sql.NullInt64 {
	if i != nil {
		return sql.NullInt64{Int64: *i, Valid: true}
	}
	return sql.NullInt64{}
}

func ptrStringOr(s *string, def string) string {
	if s != nil {
		return *s
	}
	return def
}

var isoTimestampLayouts = []string{
	isoFormat,
	time.RFC3339,
}

func isoTimestampToNullInt64(s *string) sql.NullInt64 {
	if s == nil || *s == "" {
		return sql.NullInt64{}
	}
	for _, layout := range isoTimestampLayouts {
		if t, err := time.Parse(layout, *s); err == nil {
			return sql.NullInt64{Int64: t.Unix(), Valid: true}
		}
	}
	return sql.NullInt64{}
}

func toInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case float64:
		return int64(n)
	case int:
		return int64(n)
	default:
		return 0
	}
}

func diffSubscriptions(existing, desired []string) (add, remove []string) {
	existingSet := make(map[string]struct{}, len(existing))
	for _, u := range existing {
		existingSet[u] = struct{}{}
	}
	desiredSet := make(map[string]struct{}, len(desired))
	for _, u := range desired {
		desiredSet[u] = struct{}{}
	}

	for _, u := range desired {
		if _, ok := existingSet[u]; !ok {
			add = append(add, u)
		}
	}
	for _, u := range existing {
		if _, ok := desiredSet[u]; !ok {
			remove = append(remove, u)
		}
	}
	return add, remove
}

// settingInt reads a numeric setting, returning 0 when it is unset or unparsable.
func settingInt(ctx context.Context, store Store, key string) int64 {
	val, err := store.GetSetting(ctx, key)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(val, 10, 64)
	return n
}

// settingEnabled reports whether a boolean setting is "true". An unset
// SettingAllowUserCreation counts as enabled, any other unset setting as off.
func settingEnabled(ctx context.Context, store Store, key string) bool {
	val, err := store.GetSetting(ctx, key)
	if err != nil {
		return key == SettingAllowUserCreation
	}
	return val == "true"
}

func minPasswordLength(ctx context.Context, store Store) int64 {
	return cmp.Or(settingInt(ctx, store, SettingMinPasswordLength), 8)
}

// Reasons a new sync login or account is refused. The API sends them as they
// are, the web UI turns them into sentences with createErrorMessage.
var (
	errCredentialsRequired = errors.New("username and password are required")
	errInvalidUsername     = errors.New("invalid username")
	errUsernameTaken       = errors.New("username already exists")
	errAccountExists       = errors.New("account already exists")
	errUserLimitReached    = errors.New("user limit reached for this account")
)

// passwordError is a password that breaks the length rules.
type passwordError string

func (e passwordError) Error() string { return string(e) }

// checkPasswordLength returns a passwordError for a password outside the
// allowed length. bcrypt cannot hash more than maxPasswordBytes.
func checkPasswordLength(ctx context.Context, store Store, password string) error {
	if minLen := minPasswordLength(ctx, store); int64(len(password)) < minLen {
		return passwordError(fmt.Sprintf("password must be at least %d characters", minLen))
	}
	if len(password) > maxPasswordBytes {
		return passwordError(fmt.Sprintf("password must be at most %d bytes long", maxPasswordBytes))
	}
	return nil
}

func validateCredentials(ctx context.Context, store Store, username, password string) error {
	if username == "" || password == "" {
		return errCredentialsRequired
	}
	if !isValidUsername(username) {
		return errInvalidUsername
	}
	return checkPasswordLength(ctx, store, password)
}

// createUser validates and creates a sync login for the account. It returns
// one of the errors above, a passwordError, or an internal error.
func createUser(ctx context.Context, store Store, accountID, username, password string) error {
	if err := validateCredentials(ctx, store, username, password); err != nil {
		return err
	}
	if userLimitReached(ctx, store, accountID) {
		return errUserLimitReached
	}
	if _, err := store.GetUser(ctx, username); err == nil {
		return errUsernameTaken
	}
	pwhash, err := hashPassword(password)
	if err != nil {
		return fmt.Errorf("hashing password: %w", err)
	}
	return store.CreateUser(ctx, username, pwhash, accountID)
}

// createAccount validates and creates an account and returns its ID and role.
// Any role other than admin becomes standard.
func createAccount(ctx context.Context, store Store, username, password, role string) (id, finalRole string, err error) {
	if err := validateCredentials(ctx, store, username, password); err != nil {
		return "", "", err
	}
	if role != RoleAdmin {
		role = RoleStandard
	}
	if _, err := store.GetAccount(ctx, username); err == nil {
		return "", "", errAccountExists
	}
	pwhash, err := hashPassword(password)
	if err != nil {
		return "", "", fmt.Errorf("hashing password: %w", err)
	}
	id = uuid.New().String()
	if err := store.CreateAccount(ctx, id, username, pwhash, role, time.Now()); err != nil {
		return "", "", err
	}
	return id, role, nil
}

// createErrorStatus maps a createUser or createAccount error to the HTTP
// status the API answers with. ok is false for an internal error.
func createErrorStatus(err error) (status int, ok bool) {
	var pwErr passwordError
	switch {
	case errors.Is(err, errCredentialsRequired), errors.Is(err, errInvalidUsername), errors.As(err, &pwErr):
		return http.StatusBadRequest, true
	case errors.Is(err, errUsernameTaken), errors.Is(err, errAccountExists):
		return http.StatusConflict, true
	case errors.Is(err, errUserLimitReached):
		return http.StatusForbidden, true
	}
	return http.StatusInternalServerError, false
}

// createErrorMessage is what the web UI shows for a createUser or
// createAccount error. ok is false for an internal error.
func createErrorMessage(err error) (msg string, ok bool) {
	var pwErr passwordError
	switch {
	case errors.Is(err, errCredentialsRequired):
		return "Username and password are required.", true
	case errors.Is(err, errInvalidUsername):
		return "Username must be 1-64 characters using only letters, numbers, dots, dashes, or underscores.", true
	case errors.Is(err, errUsernameTaken), errors.Is(err, errAccountExists):
		return "Username already exists. Please choose a different name.", true
	case errors.Is(err, errUserLimitReached):
		return "User limit reached. Cannot create more users.", true
	case errors.As(err, &pwErr):
		return strings.ToUpper(string(pwErr[:1])) + string(pwErr[1:]) + ".", true
	}
	return "", false
}

func userLimitReached(ctx context.Context, store Store, accountID string) bool {
	limit := settingInt(ctx, store, SettingMaxUsersPerAccount)
	if limit <= 0 {
		return false
	}
	users, err := store.ListUsersByAccount(ctx, accountID)
	if err != nil {
		return false
	}
	return int64(len(users)) >= limit
}
