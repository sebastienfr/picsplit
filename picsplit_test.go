package main

import (
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/urfave/cli/v2"
)

func TestSetupLogger(t *testing.T) {
	tests := []struct {
		name      string
		logLevel  string
		logFormat string
		wantErr   bool
	}{
		{"debug level with text format", "debug", "text", false},
		{"info level with text format", "info", "text", false},
		{"warn level with text format", "warn", "text", false},
		{"error level with text format", "error", "text", false},
		{"debug level with json format", "debug", "json", false},
		{"info level with json format", "info", "json", false},
		{"invalid level", "invalid", "text", true},
		{"invalid format", "info", "xml", true},
		{"case insensitive level", "DEBUG", "text", false},
		{"case insensitive format", "info", "JSON", false},
		{"warning alias for warn", "warning", "text", false},
	}

	saved := slog.Default()
	t.Cleanup(func() { slog.SetDefault(saved) })
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := setupLogger(tt.logLevel, tt.logFormat); (err != nil) != tt.wantErr {
				t.Errorf("setupLogger(%q, %q) = %v, want error %v", tt.logLevel, tt.logFormat, err, tt.wantErr)
			}
		})
	}
}

func TestPrintHeader(t *testing.T) {
	tests := []struct {
		logLevel, logFormat string
		shown               bool
	}{
		{"info", "text", true},
		{"debug", "text", true},
		{"warn", "text", false},
		{"error", "text", false},
		{"info", "json", false},
	}
	for _, tt := range tests {
		t.Run(tt.logLevel+" "+tt.logFormat, func(t *testing.T) {
			saved := os.Stderr
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			os.Stderr = w
			printHeader(tt.logLevel, tt.logFormat)
			os.Stderr = saved
			_ = w.Close()
			out, _ := io.ReadAll(r)

			if shown := len(out) > 0; shown != tt.shown {
				t.Errorf("banner shown on stderr: %v, want %v", shown, tt.shown)
			}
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
