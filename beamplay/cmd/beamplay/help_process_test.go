package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Run main itself in a helper process so the assertion observes its exit
// code. Every invocation stops at flag parsing, before media/display work.
func TestSubcommandHelpProcess(t *testing.T) {
	if raw := os.Getenv("BEAMPLAY_TEST_HELP_ARGS"); raw != "" {
		var args []string
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		os.Args = append([]string{"beamplay"}, args...)
		main()
		return
	}
	for _, prefix := range [][]string{
		nil, {"inspect"}, {"config", "get"}, {"config", "set"},
		{"tube"}, {"play"}, {"pattern"}, {"ab"}, {"compare"},
		{"kms-host"}, {"kms-send"},
	} {
		args := append(append([]string{}, prefix...), "--help")
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			raw, err := json.Marshal(args)
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(os.Args[0], "-test.run=^TestSubcommandHelpProcess$")
			command.Env = append(os.Environ(), "BEAMPLAY_TEST_HELP_ARGS="+string(raw), "BEAMPLAY_CPUPROFILE=")
			out, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("help request failed: %v\n%s", err, out)
			}
			if strings.Contains(string(out), "beamplay: flag: help requested") {
				t.Fatalf("help printed an error: %s", out)
			}
		})
	}
}
