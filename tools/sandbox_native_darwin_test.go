package tools

import (
	"slices"
	"strings"
	"testing"
)

func TestSeatbeltPolicy(t *testing.T) {
	root := "/private/tmp/a:b\"=\\\n"
	cmd, err := seatbeltShellCmd("echo ok", "/elsewhere", []string{root})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != "/elsewhere" || !slices.Equal(cmd.Args[1:4], []string{"-D", "AXON_ROOT_0=" + root, "-p"}) {
		t.Fatal(cmd.Dir, cmd.Args)
	}
	profile := cmd.Args[4]
	if strings.Contains(profile, root) || strings.Contains(profile, cmd.Dir) || !strings.Contains(profile, "(subpath (param \"AXON_ROOT_0\"))") {
		t.Fatal(profile)
	}
}

func TestSeatbeltWriteBoundary(t *testing.T) {
	launch, err := nativeBackend()
	if err != nil {
		t.Fatal(err)
	}
	testNativeWriteBoundary(t, launch)
}

func TestSeatbeltProbeFailure(t *testing.T) {
	if err := probeSeatbelt(t.TempDir() + "/missing"); err == nil || !strings.Contains(err.Error(), "Seatbelt 沙箱初始化失败") {
		t.Fatalf("missing Seatbelt diagnostic: %v", err)
	}
}
