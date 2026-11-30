package service

import (
	"strings"
	"testing"
)

// 线上真实故障回归（2026-11-30）：
//
// 手动匹配模式下同时勾选了「南区」和「一体机研发部」两个部门，
// 但『去除远端路径前缀』被填成了「南区」（业务部门名），而不是公司根。
// 结果：
//   - localDepartmentPath("/南区", "南区") == ""  → buildMappingResolver 里
//     `if key == "" { continue }` 把南区这条映射**静默跳过**；
//   - 同步时南区整棵树一个人都不导入，只有一体机研发部正常；
//   - 界面看起来像「多选只生效了一个」，极难从现象反推原因。
//
// 这里断言两件事：
//  1. 这种自相矛盾的配置必须在校验阶段就被拦下（不再静默丢弃整个部门）；
//  2. 前缀填公司根（正常配置）时必须放行，不能误伤。
func TestValidateRejectsStripPrefixThatSwallowsScopeRoot(t *testing.T) {
	base := DirectorySyncConfig{
		PlatformType: "wecom",
		MappingMode:  true,
		DepartmentMappings: []DepartmentMapping{
			{RemotePath: "/南区", LocalDepartmentID: "11111111-1111-1111-1111-111111111111", Include: true},
			{RemotePath: "/一体机研发部", LocalDepartmentID: "22222222-2222-2222-2222-222222222222", Include: true},
		},
	}

	// 事故配置：前缀 == 某个勾选部门本身 → 必须报错
	bad := base
	bad.StripPrefix = "南区"
	err := validateDirectoryConfig(bad, true)
	if err == nil {
		t.Fatal("前缀把已勾选部门整条裁掉时必须报错，实际放行了")
	}
	if !strings.Contains(err.Error(), "南区") {
		t.Fatalf("报错信息应指出是哪个部门出了问题，实际: %v", err)
	}

	// 带斜杠写法同样要拦住（trimSlashes 归一后比较）
	bad2 := base
	bad2.StripPrefix = "/南区/"
	if validateDirectoryConfig(bad2, true) == nil {
		t.Fatal("前缀带斜杠也应归一后识别为同一冲突")
	}

	// 正常配置：前缀填公司根，不能误伤
	ok := base
	ok.StripPrefix = "FIT2CLOUD"
	if err := validateDirectoryConfig(ok, true); err != nil {
		t.Fatalf("前缀填公司根属正常配置，不应报错，实际: %v", err)
	}

	// 不填前缀也应放行
	empty := base
	empty.StripPrefix = ""
	if err := validateDirectoryConfig(empty, true); err != nil {
		t.Fatalf("未填前缀不应报错，实际: %v", err)
	}
}

// 自动组织模式（非手动匹配）下同样要拦住：selected_department_paths 里的部门
// 被 strip_prefix 裁成空串时，那棵树同样会被整体丢弃。
func TestValidateRejectsStripPrefixSwallowingSelectedPath(t *testing.T) {
	cfg := DirectorySyncConfig{
		PlatformType:            "wecom",
		MappingMode:             false,
		StripPrefix:             "南区",
		SelectedDepartmentPaths: []string{"/南区", "/一体机研发部"},
	}
	if err := validateDirectoryConfig(cfg, true); err == nil {
		t.Fatal("自动模式下前缀吞掉已选部门也必须报错")
	}

	cfg.StripPrefix = "FIT2CLOUD"
	if err := validateDirectoryConfig(cfg, true); err != nil {
		t.Fatalf("前缀为公司根时不应报错，实际: %v", err)
	}
}

// buildMappingResolver 侧的事实确认：当 strip_prefix 与部门根同名时，
// localDepartmentPath 会返回空串——这正是映射被跳过的直接原因。
// 单独钉住这个函数的行为，避免以后改归一逻辑时悄悄放宽。
func TestLocalDepartmentPathSwallowsIdenticalPrefix(t *testing.T) {
	if got := localDepartmentPath("/南区", "南区"); got != "" {
		t.Fatalf("前缀与路径相同时应裁成空串（这是事故的根因），实际=%q", got)
	}
	if got := localDepartmentPath("/FIT2CLOUD/南区", "FIT2CLOUD"); got != "南区" {
		t.Fatalf("前缀为公司根时应得到相对路径 南区，实际=%q", got)
	}
	if got := localDepartmentPath("/FIT2CLOUD/南区", ""); got != "FIT2CLOUD/南区" {
		t.Fatalf("未配置前缀时应原样返回，实际=%q", got)
	}
}
