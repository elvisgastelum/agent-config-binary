package selfupdatetest

import (
	"context"
	"os"
	"runtime"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/selfupdate"
)

func TestInstallCheckAndRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executes a shell-script binary")
	}
	in := NewInstall(t, "0.30.0", selfupdate.ChannelStable)
	url := Serve(t, WriteRelease(t, "0.31.0", "", false), "")
	o := in.Options(url, "0.30.0")
	c := selfupdate.CheckForUpdate(context.Background(), o)
	if !c.Available {
		t.Fatalf("not available: %+v", c)
	}
	res := selfupdate.Run(context.Background(), c, o)
	if !res.Updated {
		t.Fatalf("not updated: %+v", res)
	}
	got, err := os.ReadFile(in.Exe)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "#!/bin/sh\necho 0.31.0\n" {
		t.Fatalf("exe = %q", got)
	}
}
