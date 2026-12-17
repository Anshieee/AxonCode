package cli

import (
	"context"
	"strings"
	"testing"

	"axoncode/internal/lsptest"
)

func TestLSPMenuCancel(t *testing.T) {
	lsptest.MenuHome(t)
	var out strings.Builder
	if err := RunLSP(context.Background(), strings.NewReader("1\n1\n1\n0\nq\n"), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "已固定") || !strings.Contains(out.String(), "确认执行") || strings.Count(out.String(), "LSP · 语言服务器") != 2 {
		t.Fatal(out.String())
	}
}

func TestLSPMenuConfirm(t *testing.T) {
	lsptest.MenuHome(t)
	var out strings.Builder
	if err := RunLSP(t.Context(), strings.NewReader("1\n1\n2\nq\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "固定 21.1.8 已完成") || !strings.Contains(out.String(), "托管 21.1.8 · 已固定") {
		t.Fatal(out.String())
	}
}
