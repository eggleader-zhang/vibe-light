package main

import (
	"bytes"
	"io"
	"testing"
)

func TestVersion(t *testing.T) {
	for _, command := range []string{"version", "--version", "-version"} {
		t.Run(command, func(t *testing.T) {
			var output, stderr bytes.Buffer
			if err := run([]string{command}, nil, &output, &stderr); err != nil || output.String() != version+"\n" || stderr.Len() != 0 {
				t.Fatalf("版本输出 %q，标准错误 %q，错误 %v", output.String(), stderr.String(), err)
			}
		})
	}
	if err := run([]string{"version", "多余参数"}, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("版本子命令接受了额外参数")
	}
}
