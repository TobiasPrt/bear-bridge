// Command bear-bridge puts Bear's MCP server online, behind a login and with
// undo.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	files "github.com/TobiasPrt/bear-bridge"
	"github.com/TobiasPrt/bear-bridge/internal/bridge"
	"github.com/TobiasPrt/bear-bridge/internal/config"
	"github.com/TobiasPrt/bear-bridge/internal/history"
	"github.com/TobiasPrt/bear-bridge/internal/logfile"
	"github.com/TobiasPrt/bear-bridge/internal/setup"
	"github.com/TobiasPrt/bear-bridge/internal/ui"
)

// version is set by the release build.
var version = "dev"

// usage explains the commands.
func usage(u *ui.UI) {
	u.Title("bear-bridge", version, "Puts your Bear notes online for your agents, behind a login.")
	u.Section("Commands")
	u.Command("bear-bridge setup", "install, or repair an installation")
	u.Command("bear-bridge doctor [--cloudflare]", "check everything and say what to fix")
	u.Command("bear-bridge token add [name]", "let an unattended bot in")
	u.Command("bear-bridge token remove <name>", "shut a bot out")
	u.Command("bear-bridge restart", "restart, for example after an update")
	u.Command("bear-bridge version", "show the version")
	u.Section("Used by the background jobs")
	u.Command("bear-bridge serve", "run the bridge")
	u.Command("bear-bridge keep-bear", "start Bear hidden if it is not running")
	u.Section("Option")
	u.Command("--dir <folder>", "other folder for settings and history")
	u.End()
}

func main() {
	err := run(os.Args[1:])
	switch {
	case err == nil:
	case errors.Is(err, flag.ErrHelp):
		usage(ui.New(os.Stdout))
	default:
		u := ui.New(os.Stderr)
		u.Error(err)
		u.End()
		os.Exit(1)
	}
}

var errUsage = errors.New("unknown command, see: bear-bridge help")

func run(args []string) error {
	dir, err := config.DefaultDir()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("bear-bridge", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	folder := flags.String("dir", string(dir), "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if dir = config.Dir(*folder); !filepath.IsAbs(*folder) {
		return errors.New("--dir needs a full path")
	}
	args = flags.Args()
	if len(args) == 0 {
		return flag.ErrHelp
	}
	env, err := setup.NewEnv(dir, version, files.AgentGuide)
	if err != nil {
		return err
	}
	ctx := context.Background()

	command, rest := args[0], args[1:]
	if command == "token" && len(rest) > 0 {
		command, rest = "token "+rest[0], rest[1:]
	}
	want := map[string]int{"doctor": 1, "token add": 1, "token remove": 1}[command]
	if len(rest) > want {
		return errUsage
	}
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	switch command {
	case "setup":
		return env.Setup(ctx)
	case "doctor":
		if first != "" && first != "--cloudflare" {
			return errUsage
		}
		return env.Doctor(ctx, first != "")
	case "token add":
		return env.TokenAdd(ctx, first)
	case "token remove":
		return env.TokenRemove(ctx, first)
	case "restart":
		return env.Restart(ctx)
	case "serve":
		return serve(dir)
	case "keep-bear":
		c, err := dir.Load()
		if err != nil {
			return err
		}
		return env.KeepBear(ctx, c)
	case "version", "--version":
		fmt.Println(version)
		return nil
	case "help":
		return flag.ErrHelp
	}
	return errUsage
}

func serve(dir config.Dir) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	out, err := logfile.Open(filepath.Join(dir.Logs(), "bridge.log"))
	if err != nil {
		return err
	}
	defer out.Close()
	log := slog.New(slog.NewTextHandler(out, nil))
	err = bridge.New(history.Store{Dir: dir.History()}, files.AgentGuide, log).Serve(ctx, dir, version)
	if err != nil {
		log.Error("stopped", "error", err)
	}
	return err
}
