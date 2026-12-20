package main

import (
	"testing"

	"github.com/urfave/cli/v2"
)

func TestSetupLogger(t *testing.T) {
	tests := []struct {
		name      string
		logLevel  string
		logFormat string
	}{
		{"debug level with text format", "debug", "text"},
		{"info level with text format", "info", "text"},
		{"warn level with text format", "warn", "text"},
		{"error level with text format", "error", "text"},
		{"debug level with json format", "debug", "json"},
		{"info level with json format", "info", "json"},
		{"invalid level defaults to info", "invalid", "text"},
		{"invalid format defaults to text", "info", "invalid"},
		{"case insensitive level", "DEBUG", "text"},
		{"case insensitive format", "info", "JSON"},
		{"warning alias for warn", "warning", "text"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Test that setupLogger doesn't panic
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("setupLogger(%q, %q) panicked: %v", tt.logLevel, tt.logFormat, r)
				}
			}()
			setupLogger(tt.logLevel, tt.logFormat)
		})
	}
}

func TestCheckMergeFlagPlacement(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{"options before the folders", []string{"merge", "--mode", "dryrun", "A", "T"}, false},
		{"no option", []string{"merge", "A", "T"}, false},
		{"folder starting with a dash", []string{"merge", "./-A", "T"}, false},
		{"option after the folders", []string{"merge", "A", "T", "--mode=dryrun"}, true},
		{"force after the folders", []string{"merge", "A", "T", "--force"}, true},
		{"option before the command", []string{"--mode", "dryrun", "merge", "A", "T"}, true},
		{"alias before the command", []string{"-m", "dryrun", "merge", "A", "T"}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flags := func() []cli.Flag {
				return []cli.Flag{
					&cli.StringFlag{Name: "mode", Aliases: []string{"m"}, Value: "run"},
					&cli.BoolFlag{Name: flagForce, Aliases: []string{"f"}},
				}
			}
			app := &cli.App{
				Flags:    flags(),
				Commands: []*cli.Command{{Name: cmdMerge, Flags: flags(), Action: checkMergeFlagPlacement}},
			}
			err := app.Run(append([]string{appName}, tt.args...))
			if (err != nil) != tt.wantErr {
				t.Errorf("got error %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
