// Command standin is a Cloudflare, a cloudflared and a Bear that are not real,
// to try bear-bridge as a whole: with its real background jobs, but without an
// account and without touching your notes. CONTRIBUTING.md shows how.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/bear/beartest"
	"github.com/TobiasPrt/bear-bridge/internal/cloudflare/cftest"
	"github.com/TobiasPrt/bear-bridge/internal/config"
)

func main() {
	beartest.Main() // it is started again as Bear's command line tool
	log.SetFlags(log.Ltime)
	if len(os.Args) > 1 && os.Args[1] == "tunnel" {
		log.Fatal(tunnel(os.Args[1:]))
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// tunnel acts as cloudflared. Requests do not go through it, because the
// stand-in and the bridge are on the same Mac.
func tunnel(args []string) error {
	i := slices.Index(args, "--metrics")
	if i < 0 || i+1 >= len(args) {
		return errors.New("--metrics is missing")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return http.ListenAndServe(args[i+1], http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := os.Stat(filepath.Join(filepath.Dir(self), noTunnel)); err == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
}

const noTunnel = "no-tunnel"

func run() error {
	name := flag.String("name", "demo", "name of the test setup")
	port := flag.Int("port", 18376, "port of the stand-in; the test setup gets the next two")
	fresh := flag.Bool("new-account", false, "an account without a domain, a workers.dev name and Zero Trust; the last turns on by itself after 20 seconds")
	slow := flag.Int("slow", 0, "how many requests a new address fails at first")
	broken := flag.Bool("no-tunnel", false, "a network that lets no tunnel through")
	click := flag.Bool("no-page", false, "allow each sign-in at once, without a page to click on")
	flag.Parse()

	vars := map[string]string{
		"BEAR_BRIDGE_TEST": *name, "BEAR_BRIDGE_TEST_PORT": fmt.Sprint(*port + 1),
		"BEAR_BRIDGE_TEST_CLOUDFLARE": fmt.Sprintf("http://127.0.0.1:%d", *port),
	}
	instance, err := config.InstanceFrom(func(s string) string { return vars[s] })
	if err != nil {
		return err
	}
	dir, err := instance.Dir()
	if err != nil {
		return err
	}

	// The background jobs need a program that stays, also after "go run".
	home := filepath.Join(os.TempDir(), instance.Name)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	self := filepath.Join(home, "standin")
	if now, err := os.Executable(); err != nil {
		return err
	} else if now != self {
		data, err := os.ReadFile(now)
		if err != nil {
			return err
		}
		_ = os.Remove(self)
		if err := os.WriteFile(self, data, 0o700); err != nil {
			return err
		}
		return syscall.Exec(self, append([]string{self}, os.Args[1:]...), os.Environ())
	}
	_ = os.Remove(filepath.Join(home, noTunnel))
	if *broken {
		if err := os.WriteFile(filepath.Join(home, noTunnel), nil, 0o600); err != nil {
			return err
		}
	}
	bear, err := beartest.Install(home)
	if err != nil {
		return err
	}
	if len(bear.Notes()) == 0 {
		bear.Put(beartest.Note{ID: "NOTE-1", Content: "# Packing list\n\n- Tent\n- Torch\n"}, beartest.Note{ID: "NOTE-2", Content: "# Diary\n\n#private"})
	}
	if _, err := os.Stat(dir.Config()); errors.Is(err, os.ErrNotExist) {
		if err := dir.Save(config.Config{BearCLI: bear.Path}); err != nil {
			return err
		}
	}

	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	api := cftest.Start()
	defer api.Close()
	api.Ask, api.Slow = !*click, *slow
	if *fresh {
		api.Sub, api.Zones, api.ZeroTrust = "", nil, false
		asked := false
		api.Refuse = func(call string) int {
			if strings.HasSuffix(call, "/access/organizations") && !asked {
				asked = true
				time.AfterFunc(20*time.Second, func() { api.Edit(func() { api.ZeroTrust = true }) })
			}
			return 0
		}
	}
	go func() {
		log.Fatal(http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// What the stand-in holds, to look at it.
			if r.URL.Path == "/standin" {
				w.Header().Set("Content-Type", "application/json")
				api.Edit(func() {
					e := json.NewEncoder(w)
					e.SetIndent("", "  ")
					_ = e.Encode(map[string]any{
						"apps": api.Apps, "policies": api.Policies, "tokens": api.Tokens, "tunnels": api.Tunnels, "tunnel_settings": api.Configs, "services": api.Services,
						"workers": api.Scripts, "routes": api.Routes, "dns": api.Records, "rules": api.Ruleset, "name": api.Sub, "open_without_login": api.Exposed,
					})
				})
				return
			}
			log.Println(r.Method, r.Host, r.URL.Path)
			api.ServeHTTP(w, r)
		})))
	}()

	vars["BEAR_BRIDGE_TEST_CLOUDFLARED"] = self
	fmt.Printf("The stand-in runs until you press Ctrl-C. It forgets everything then.\n\nIn another window, before you start bear-bridge or the app from there:\n\n")
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		fmt.Printf("  export %s=%s\n", k, vars[k])
	}
	fmt.Printf("\nSettings:       %s\nMade-up notes:  %s\nIts Cloudflare: http://127.0.0.1:%d/standin\n\nTo clean up, run \"bear-bridge remove\" in the other window first.\n\n", dir, home, *port)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	return nil
}
