package service

import (
	"strings"
	"testing"
	"time"

	"github.com/self/dockgate/internal/model"
)

func TestParseInviteCode(t *testing.T) {
	cases := map[string]string{
		"https://docker.example.com/invite/iv_7FKs92abcdef":  "iv_7FKs92abcdef",
		"https://docker.example.com/invite/iv_7FKs92abcdef/": "iv_7FKs92abcdef",
		"  iv_7FKs92abcdef ":      "iv_7FKs92abcdef",
		"/invite/iv_7FKs92abcdef": "iv_7FKs92abcdef",
	}
	for in, want := range cases {
		got, err := ParseInviteCode(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "https://x/invite/", "abc", "https://x/other/iv_1234567890"} {
		if _, err := ParseInviteCode(bad); err == nil && bad != "https://x/other/iv_1234567890" {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestNormalizeActions(t *testing.T) {
	// preset without explicit actions never includes high-risk actions
	got, err := normalizeActions(model.ResourceContainer, model.PresetFull, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range got {
		if model.HighRisk[a] {
			t.Fatalf("preset expansion included high-risk action %s", a)
		}
	}
	// explicit high-risk action is kept, canonical order applied
	got, err = normalizeActions(model.ResourceContainer, "", []model.Action{model.ContainerExec, model.ContainerRead})
	if err != nil || len(got) != 2 || got[0] != model.ContainerRead || got[1] != model.ContainerExec {
		t.Fatalf("explicit actions: %v %v", got, err)
	}
	if _, err := normalizeActions(model.ResourceImage, "", []model.Action{model.ContainerExec}); err == nil {
		t.Fatal("cross-type action should be rejected")
	}
}

func TestSentence(t *testing.T) {
	g := &model.Grant{ResourceType: model.ResourceContainer, ResourceLabel: "nginx", Actions: []model.Action{model.ContainerRead, model.ContainerLogs, model.ContainerRestart}, Mode: model.ModeTemporary, DurationSeconds: 3600}
	zh := Sentence(g, "https://d/invite/iv_x", 10*time.Minute, "zh")
	for _, want := range []string{"容器 nginx", "查看状态、查看日志、重启", "有效期 1 小时", "10 分钟", "https://d/invite/iv_x"} {
		if !strings.Contains(zh, want) {
			t.Errorf("zh sentence missing %q: %s", want, zh)
		}
	}
	g.Mode, g.DurationSeconds = model.ModePersistent, 0
	en := Sentence(g, "https://d/invite/iv_x", 10*time.Minute, "en")
	if !strings.Contains(en, "persistent") || !strings.Contains(en, "inspect, read logs, restart") {
		t.Errorf("en sentence: %s", en)
	}
	if humanDuration(7*24*time.Hour, "zh") != "7 天" || humanDuration(24*time.Hour, "en") != "1 day" {
		t.Errorf("humanDuration: %s %s", humanDuration(7*24*time.Hour, "zh"), humanDuration(24*time.Hour, "en"))
	}
}
