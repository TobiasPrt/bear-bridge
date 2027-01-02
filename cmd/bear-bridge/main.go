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
	"slices"
	"syscall"
	"time"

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
	u.Command("bear-bridge check [--bear-settings]", "see whether this Mac is ready; with the option, look at Bear's settings too")
	u.Command("bear-bridge setup", "install, or repair an installation")
	u.Command("bear-bridge doctor [--cloudflare]", "check everything and say what to fix")
	u.Command("bear-bridge token add [name]", "let an unattended bot in")
	u.Command("bear-bridge token remove <name>", "shut a bot out")
	u.Command("bear-bridge token list", "show the bots and until when they may come in")
	u.Command("bear-bridge restart", "restart, for example after an update")
	u.Command("bear-bridge jobs", "show which version the background jobs run")
	u.Command("bear-bridge take-over", "let the background jobs run this version")
	u.Command("bear-bridge remove", "take it away from this Mac and from Cloudflare")
	u.Command("bear-bridge version", "show the version")
	u.Section("Used by the background jobs")
	u.Command("bear-bridge serve", "run the bridge")
	u.Command("bear-bridge keep-bear", "start Bear hidden if it is not running")
	u.Section("Options before the command")
	u.Command("--dir <folder>", "other folder for settings and history")
	u.Section("For programs")
	u.Text("Add --json to a command to get events and questions as JSON, one per line. docs/json.md in the repository explains them.")
	u.End()
}

func main() {
	app := slices.Contains(os.Args[1:], "--json")
	settings := slices.Contains(os.Args[1:], "--bear-settings")
	args := slices.DeleteFunc(slices.Clone(os.Args[1:]), func(s string) bool { return s == "--json" || s == "--bear-settings" })
	var wire *setup.Wire
	if app {
		// A program that is gone must not end this one before it has given back
		// its access to Cloudflare.
		signal.Ignore(syscall.SIGPIPE)
		wire = setup.NewWire(os.Stdin, os.Stdout)
	}
	err := run(args, settings, wire)
	switch {
	case err == nil:
	case wire != nil:
		wire.End(err)
		os.Exit(1)
	case errors.Is(err, flag.ErrHelp):
		usage(ui.New(os.Stdout))
	default:
		u := ui.New(os.Stderr)
		u.Error(err)
		if !errors.Is(err, errUsage) {
			u.Text(setup.Help)
		}
		u.End()
		os.Exit(1)
	}
}

// giveBackOnSignal gives back what a command holds when it is stopped from
// outside, such as with Ctrl-C.
func giveBackOnSignal(env *setup.Env) {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-stop
		signal.Stop(stop) // a second time ends at once
		_, _ = fmt.Fprintln(os.Stderr)
		env.Close()
		os.Exit(130)
	}()
}

var errUsage = errors.New("unknown command, see: bear-bridge help")

// run runs one command. With settings, it may look at Bear's settings.
func run(args []string, settings bool, wire *setup.Wire) error {
	instance, err := config.InstanceFrom(os.Getenv)
	if err != nil {
		return err
	}
	dir, err := instance.Dir()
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
	env, err := setup.NewEnv(instance, dir, version, files.AgentGuide, files.Worker)
	if err != nil {
		return err
	}
	env.ReadSettings = settings
	if wire != nil {
		env.Talk(wire)
	}
	ctx := context.Background()

	command, rest := args[0], args[1:]
	if command == "token" && len(rest) > 0 {
		command, rest = "token "+rest[0], rest[1:]
	}
	want := map[string]int{"doctor": 1, "token add": 1, "token remove": 1}[command]
	if len(rest) > want || settings && command != "check" && command != "setup" && command != "doctor" {
		return errUsage
	}
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	switch command {
	case "setup", "doctor", "token add", "token remove", "remove":
		giveBackOnSignal(env)
	}
	switch command {
	case "check":
		return env.Check(ctx)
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
	case "token list":
		return env.TokenList(ctx)
	case "remove":
		return env.Remove(ctx)
	case "restart":
		return env.Restart(ctx)
	case "jobs":
		return env.Jobs(ctx)
	case "take-over":
		return env.TakeOver(ctx)
	case "serve":
		return serve(instance, dir)
	case "keep-bear":
		return env.StartBear(ctx)
	case "version", "--version":
		fmt.Println(version)
		return nil
	case "help":
		return flag.ErrHelp
	}
	return errUsage
}

func serve(instance config.Instance, dir config.Dir) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	out, err := logfile.Open(filepath.Join(dir.Logs(), "bridge.log"))
	if err != nil {
		return err
	}
	defer out.Close()
	log := slog.New(slog.NewTextHandler(out, nil))
	err = bridge.New(history.Store{Dir: dir.History()}, files.AgentGuide, log).Serve(ctx, dir, instance.HTTP(10*time.Second), version)
	if err != nil {
		log.Error("stopped", "error", err)
	}
	return err
}
