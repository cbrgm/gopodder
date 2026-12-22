package gopodder

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
)

const (
	settingEnvPrefix      = "GOPODDER_SETTING_"
	maxSessionMaxAgeHours = math.MaxInt32 / 3600
)

var (
	boolSettings = []string{SettingSelfRegistration, SettingAllowUserCreation, SettingAllowSharing, SettingAllowAPIKeys}
	intSettings  = []string{
		SettingMaxUsersPerAccount, SettingMaxAPIKeys, SettingMinPasswordLength,
		SettingSessionMaxAge, SettingEpisodeRetention, SettingInactiveAccountDays,
	}
)

// applyEnvSettings writes every GOPODDER_SETTING_<NAME> variable to the settings
// table, so the table stays the one place a setting is read from. Unknown names
// are an error: the table also holds the schema version, and a typo should not
// start a server with other settings than the admin asked for.
func applyEnvSettings(ctx context.Context, logger *slog.Logger, store Store, environ []string) error {
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		suffix, ok := strings.CutPrefix(name, settingEnvPrefix)
		if !ok {
			continue
		}
		key := strings.ToLower(suffix)

		switch {
		case slices.Contains(boolSettings, key):
			b, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("%s: %q is not true or false", name, value)
			}
			value = strconv.FormatBool(b)
		case slices.Contains(intSettings, key):
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return fmt.Errorf("%s: %q is not a whole, non-negative number", name, value)
			}
			if msg := checkSettingRange(key, n); msg != "" {
				return fmt.Errorf("%s: %s", name, msg)
			}
			if key == SettingMaxAPIKeys {
				n = max(n, 1)
			}
			value = strconv.Itoa(n)
		default:
			return fmt.Errorf("%s: unknown setting", name)
		}

		if err := store.SetSetting(ctx, key, value); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		logger.Info("setting applied from environment", "setting", key, "value", value)
	}
	return nil
}

// checkSettingRange holds the limits of the numeric settings that have some.
// It returns the message shown to the admin, or "" when n is fine.
func checkSettingRange(key string, n int) string {
	switch {
	case key == SettingSessionMaxAge && n < 1:
		return "Session max age must be at least 1 hour."
	case key == SettingSessionMaxAge && n > maxSessionMaxAgeHours:
		return fmt.Sprintf("Session max age must be at most %d hours.", maxSessionMaxAgeHours)
	case key == SettingMinPasswordLength && n > maxPasswordBytes:
		return fmt.Sprintf("Minimum password length must be at most %d.", maxPasswordBytes)
	case key == SettingEpisodeRetention && n != 0 && (n < minEpisodeRetentionDays || n > maxEpisodeRetentionDays):
		return fmt.Sprintf("Episode retention must be 0 (disabled) or between %d and %d days.", minEpisodeRetentionDays, maxEpisodeRetentionDays)
	case key == SettingInactiveAccountDays && n != 0 && (n < minInactiveAccountDays || n > maxInactiveAccountDays):
		return fmt.Sprintf("Inactive account days must be 0 (disabled) or between %d and %d days.", minInactiveAccountDays, maxInactiveAccountDays)
	}
	return ""
}
