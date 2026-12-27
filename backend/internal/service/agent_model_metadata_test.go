//go:build agent

package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func TestAgentModelMetadataIsPublicAndBoundToSelectedRoute(t *testing.T) {
	config := EffectiveLLMConfig{
		LLMConfig: LLMConfig{BaseURL: "https://internal.example/v1", ModelName: "deepseek-flash", APIKey: "private-test-token"},
		Source:    LLMConfigSourcePersonal,
	}
	binding := config.ModelRouteBinding("test-signing-key")
	info := config.PublicMetadata()
	if info.Name != "deepseek-flash" || info.Source != "personal" || info.Degraded || info.ToolSupport != "unverified" {
		t.Fatalf("unexpected public model metadata: %+v", info)
	}
	raw, err := json.Marshal(info)
	mustAgentTestNoError(t, err)
	for _, private := range []string{config.BaseURL, config.APIKey} {
		if strings.Contains(string(raw), private) || strings.Contains(binding, private) {
			t.Fatal("private routing information escaped the model metadata")
		}
	}
	config.ModelName = "https://secret-endpoint.example/private"
	if config.PublicMetadata().Name != "" || config.ModelRouteBinding("test-signing-key") == binding {
		t.Fatal("unsafe name escaped or actual routing change was ignored")
	}
	config.Source, config.UsingBackup = LLMConfigSourcePlatform, true
	info = config.PublicMetadata()
	if info.Source != "backup" || !info.Degraded || info.Reason != "personal_config_incomplete" {
		t.Fatalf("fallback metadata did not match selected platform route: %+v", info)
	}
}

func TestAgentConfigServiceBackupMetadataFollowsActualSelection(t *testing.T) {
	db := openAgentConfigTestDB(t)
	platform := NewConfigService(query.Use(db))
	seedPlatformLLMConfig(t, db)
	config := NewAgentConfigService(db, platform)
	ctx := t.Context()
	const userID = 7
	defaultRoute, err := config.ResolveEffectiveConfig(ctx, userID)
	mustAgentTestNoError(t, err)
	if metadata := defaultRoute.PublicMetadata(); metadata.Source != "platform" || metadata.Degraded {
		t.Fatalf("normal platform default marked as backup: %+v", metadata)
	}
	mustAgentTestNoError(t, config.SavePersonalConfig(ctx, userID, &LLMConfig{
		BaseURL: "https://personal.example/v1", ModelName: "personal-model", APIKey: "fixture-personal-key",
	}, false))
	personal, err := config.ResolveEffectiveConfig(ctx, userID)
	mustAgentTestNoError(t, err)
	if metadata := personal.PublicMetadata(); metadata.Source != "personal" || metadata.Degraded {
		t.Fatalf("complete personal route marked as degraded: %+v", metadata)
	}
	for _, column := range []string{"model_name", "encrypted_api_key"} {
		t.Run(column, func(t *testing.T) {
			mustAgentTestNoError(t, db.Model(&model.UserLLMConfig{}).Where("user_id = ?", userID).
				Updates(map[string]any{"model_name": "personal-model", column: ""}).Error)
			fallback, err := config.ResolveEffectiveConfig(t.Context(), userID)
			mustAgentTestNoError(t, err)
			if metadata := fallback.PublicMetadata(); metadata.Source != agentBackupModelSource || !metadata.Degraded ||
				fallback.Source != LLMConfigSourcePlatform || metadata.Name != defaultRoute.ModelName {
				t.Fatalf("metadata disagrees with the actual backup route: %+v", metadata)
			}
		})
	}
}
