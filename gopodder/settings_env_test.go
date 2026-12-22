package gopodder

import (
	"context"
	"log/slog"
	"testing"
)

func TestApplyEnvSettings(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)

	t.Run("writes known settings", func(t *testing.T) {
		store := openTestStore(t)
		err := applyEnvSettings(ctx, logger, store, []string{
			"PATH=/bin",
			"GOPODDER_LOG_LEVEL=debug",
			"GOPODDER_SETTING_EPISODE_RETENTION_DAYS=0",
			"GOPODDER_SETTING_SELF_REGISTRATION=1",
			"GOPODDER_SETTING_MAX_API_KEYS_PER_ACCOUNT=0",
			"GOPODDER_SETTING_MIN_PASSWORD_LENGTH=72",
		})
		if err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{
			SettingEpisodeRetention:  "0",
			SettingSelfRegistration:  "true",
			SettingMaxAPIKeys:        "1",
			SettingMinPasswordLength: "72",
		} {
			if got, _ := store.GetSetting(ctx, key); got != want {
				t.Errorf("%s = %q, want %q", key, got, want)
			}
		}
	})

	for _, kv := range []string{
		"GOPODDER_SETTING_SCHEMA_VERSION=0",
		"GOPODDER_SETTING_EPISODE_RETENTION=0",
		"GOPODDER_SETTING_EPISODE_RETENTION_DAYS=3",
		"GOPODDER_SETTING_EPISODE_RETENTION_DAYS=",
		"GOPODDER_SETTING_SESSION_MAX_AGE_HOURS=0",
		"GOPODDER_SETTING_SESSION_MAX_AGE_HOURS=596524",
		"GOPODDER_SETTING_SESSION_MAX_AGE_HOURS=3000000",
		"GOPODDER_SETTING_MAX_USERS_PER_ACCOUNT=-1",
		"GOPODDER_SETTING_MIN_PASSWORD_LENGTH=73",
		"GOPODDER_SETTING_ALLOW_SHARING=yes",
	} {
		t.Run("rejects "+kv, func(t *testing.T) {
			store := openTestStore(t)
			before, _ := store.GetSetting(ctx, settingSchemaVersion)
			if err := applyEnvSettings(ctx, logger, store, []string{kv}); err == nil {
				t.Error("want an error")
			}
			if after, _ := store.GetSetting(ctx, settingSchemaVersion); after != before {
				t.Errorf("schema version changed from %q to %q", before, after)
			}
		})
	}
}
