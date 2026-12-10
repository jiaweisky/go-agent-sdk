package main

import (
	"context"
	"testing"

	"github.com/jiaweisky/go-agent-sdk/pkg/computer"
)

func TestMatchRouteGoal(t *testing.T) {
	routes := []computer.Route{
		{Goal: "打开", Steps: []computer.Step{{}}},
		{Goal: "打开设置", Steps: []computer.Step{{}}},
		{Goal: "查看新闻", Steps: []computer.Step{{}}},
		{Goal: "删除", Disabled: true, Steps: []computer.Step{{}}},
		{Goal: "支付", Stale: true, Steps: []computer.Step{{}}},
		{Goal: "空步骤", Steps: nil},
	}

	cases := []struct {
		input string
		want  string
	}{
		{"打开设置", "打开设置"},
		{"打开设置，然后关闭", "打开设置"},
		{"查看新闻 总结一下", "查看新闻"},
		{"请帮我打开设置", ""},
		{"不要打开设置", ""},
		{"删除账号", ""},
		{"支付账单", ""},
		{"空步骤", ""},
		{"", ""},
	}

	for _, test := range cases {
		if got := matchRouteGoal(routes, test.input); got != test.want {
			t.Fatalf("matchRouteGoal(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}

func TestAutoReplayRequiresAutoApprove(t *testing.T) {
	// Without --yolo the turn must not run GUI actions before the model, so
	// auto-replay returns the input unchanged.
	c := &chat{}

	if got := c.autoReplay(context.Background(), "打开设置"); got != "打开设置" {
		t.Fatalf("autoReplay = %q, want unchanged input when not auto-approving", got)
	}
}
