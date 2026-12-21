package repository

import (
	"context"
	"fmt"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/group"
	"github.com/Wei-Shaw/sub2api/ent/predicate"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 旧版迁移 008 会生成一个 Claude 分组，服务器简易模式还会再建一个，
// 并额外创建第二个 Antigravity 分组。仅桌面端使用独立的初始化逻辑。
// 保留稳定的内部名称和 ID，切换语言时无需迁移账号或密钥。
func ensureDesktopDefaultGroups(ctx context.Context, client *dbent.Client) error {
	if err := backfillSimpleModeGrokDefaultImageGeneration(ctx, client); err != nil {
		return err
	}
	// 只处理一次历史重复项。两个分组都被使用时必须保留两者，不能自动
	// 合并，因为那会让原本隔离的 API 密钥获得另一个分组的账号。
	if _, err := client.ExecContext(ctx, desktopGroupUpgrade); err != nil {
		return fmt.Errorf("upgrade desktop default groups: %w", err)
	}
	for _, platform := range []string{service.PlatformAnthropic, service.PlatformOpenAI,
		service.PlatformGemini, service.PlatformAntigravity, service.PlatformGrok} {
		exists, err := client.Group.Query().Where(group.PlatformEQ(platform), group.DeletedAtIsNil()).Exist(ctx)
		if err != nil {
			return fmt.Errorf("check desktop groups for %s: %w", platform, err)
		}
		// 用户已重命名或自行创建分组时，重启不应再凭名称补建。
		if !exists {
			if err := createGroupIfNotExists(ctx, client, platform+"-default", platform); err != nil {
				return err
			}
		}
	}
	return nil
}

// 一条语句将迁移标记和软删除一起提交。只匹配旧版的固定名称和描述，
// 优先保留有引用或被编辑过的那一组，其次保留标准名称或编号 1。
// 使用记录和回退关系也算引用，避免影响历史查询与请求路由。
const desktopGroupUpgrade = `
WITH first_run AS (
    INSERT INTO settings (key,value,updated_at)
    VALUES ('subrelay_desktop_default_groups_v1','1',NOW())
    ON CONFLICT (key) DO NOTHING RETURNING key
), presets AS (
    SELECT g.id, g.platform, g.name,
        (g.created_at = g.updated_at AND g.status = 'active'
         AND NOT EXISTS (SELECT FROM account_groups WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM api_keys WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM usage_logs WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM groups WHERE fallback_group_id=g.id OR fallback_group_id_on_invalid_request=g.id)
         AND NOT EXISTS (SELECT FROM user_allowed_groups WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM user_group_rate_multipliers WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM user_subscriptions WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM channel_groups WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM composite_model_routes WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM redeem_codes WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM prompt_audit_jobs WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM prompt_audit_events WHERE group_id=g.id)
         AND NOT EXISTS (SELECT FROM content_moderation_logs WHERE group_id=g.id)
        ) AS unused
    FROM groups g, first_run
    WHERE g.deleted_at IS NULL AND (
        (g.platform='anthropic' AND g.name='default' AND g.description='Default group')
        OR (g.description='Auto-created default group' AND (
            (g.platform='anthropic' AND g.name='anthropic-default')
            OR (g.platform='antigravity' AND g.name IN ('antigravity-default-1','antigravity-default-2'))
        ))
    )
), ranked AS (
    SELECT id, platform, unused, row_number() OVER (PARTITION BY platform ORDER BY unused, name) AS position
    FROM presets
)
UPDATE groups g SET
    deleted_at=CASE WHEN r.position>1 THEN NOW() ELSE NULL END,
    name=CASE WHEN r.position=1 THEN r.platform || '-default' ELSE g.name END,
    description=CASE WHEN r.position=1 THEN 'Auto-created default group' ELSE g.description END
FROM ranked r WHERE g.id=r.id AND r.unused AND (
    r.position>1 OR (g.name<>r.platform || '-default' AND NOT EXISTS (
        SELECT FROM groups other WHERE other.name=r.platform || '-default' AND other.deleted_at IS NULL
    ))
)`

// 按显示名搜索也必须在分页前完成。把匹配的中英文预置名加入原有查询，
// 不把用户输入改写成英文关键字，以免漏掉中文自建组。
func desktopGroupSearch(match predicate.Group, search string) predicate.Group {
	keyword := strings.ToLower(search)
	for platform, brand := range map[string]string{
		service.PlatformAnthropic: "claude", service.PlatformOpenAI: "openai",
		service.PlatformGemini: "gemini", service.PlatformAntigravity: "antigravity", service.PlatformGrok: "grok",
	} {
		if strings.Contains(brand+" 默认分组", keyword) || strings.Contains(brand+" default group", keyword) {
			names := []string{platform + "-default"}
			if platform == service.PlatformAntigravity {
				names = append(names, "antigravity-default-1", "antigravity-default-2")
			}
			match = group.Or(match, group.And(group.PlatformEQ(platform), group.NameIn(names...), group.DescriptionEQ(simpleModeDefaultGroupDescription)))
		}
	}
	if strings.Contains("claude 初始分组", keyword) || strings.Contains("claude initial group", keyword) {
		match = group.Or(match, group.And(group.PlatformEQ(service.PlatformAnthropic), group.NameEQ("default"), group.DescriptionEQ("Default group")))
	}
	return match
}
