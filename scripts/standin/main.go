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
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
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
	update := flag.String("release", "", "a newer version that the app finds on GitHub, such as 9.0.0")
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
	mac := newMac(filepath.Join(home, "mac"))
	if err := os.MkdirAll(mac.app(), 0o700); err != nil {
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
	bear, err := beartest.Install(mac.app())
	if err != nil {
		return err
	}
	if err := mac.change(url.Values{"bear": {"fine"}, "lock": {"off"}, "pro": {"on"}, "sync": {"on"}, "sleep": {"off"}}); err != nil {
		return err
	}
	bear.LockApp(beartest.Unlocked) // it may be on since the last time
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
	var wait atomic.Int64
	refuse := "" // the part of a call that fails
	accounts, zones, sub := api.Accounts, api.Zones, api.Sub
	if *fresh {
		api.Sub, api.Zones, api.ZeroTrust = "", nil, false
	}
	asked := !*fresh
	api.Refuse = func(call string) int {
		if strings.HasSuffix(call, "/access/organizations") && !asked {
			asked = true
			time.AfterFunc(20*time.Second, func() { api.Edit(func() { api.ZeroTrust = true }) })
		}
		if refuse != "" && strings.Contains(call, refuse) {
			return http.StatusInternalServerError
		}
		return 0
	}
	go func() {
		log.Fatal(http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// What the app asks GitHub.
			if r.Host == "api.github.com" || strings.HasPrefix(r.URL.Path, "/repos/") {
				if *update == "" {
					http.NotFound(w, r)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v" + *update, "html_url": "https://github.com/TobiasPrt/bear-bridge/releases/tag/v" + *update})
				return
			}
			// Change this Mac or Cloudflare, to see what happens.
			if r.URL.Path == "/standin" && r.Method == http.MethodPost {
				q := r.URL.Query()
				if q.Has("release") {
					*update = q.Get("release")
				}
				if q.Has("tunnel") {
					_ = os.Remove(filepath.Join(home, noTunnel))
					if q.Get("tunnel") == "off" {
						_ = os.WriteFile(filepath.Join(home, noTunnel), nil, 0o600)
					}
				}
				if q.Has("wait") { // milliseconds before each answer
					ms, _ := strconv.Atoi(q.Get("wait"))
					wait.Store(int64(ms))
				}
				api.Edit(func() {
					if q.Has("refuse") {
						refuse = q.Get("refuse")
					}
					if q.Has("slow") {
						api.Slow, _ = strconv.Atoi(q.Get("slow"))
					}
					if q.Has("permission") {
						api.Lacks = map[bool]string{true: "workers-scripts.admin"}[q.Get("permission") == "off"]
					}
					if q.Has("login") {
						api.ZeroTrust = q.Get("login") == "on"
					}
					if q.Has("accounts") {
						api.Accounts = accounts[:1]
						if q.Get("accounts") == "two" {
							api.Accounts = append(slices.Clone(accounts[:1]), map[string]any{"id": "account-2", "name": "Garden club"})
						}
					}
					if q.Has("domain") {
						api.Zones = nil
						if q.Get("domain") == "on" {
							api.Zones = zones
						}
					}
					if q.Has("name") {
						api.Sub = ""
						if q.Get("name") == "on" {
							api.Sub = sub
						}
					}
				})
				if q.Has("lock") {
					bear.LockApp(map[bool]beartest.AppLock{true: beartest.LockedAtStart}[q.Get("lock") == "on"])
				}
				if err := mac.change(q); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
				}
				return
			}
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
			time.Sleep(time.Duration(wait.Load()) * time.Millisecond)
			api.ServeHTTP(w, r)
		})))
	}()

	vars["BEAR_BRIDGE_TEST_CLOUDFLARED"], vars["BEAR_BRIDGE_TEST_MAC"] = self, mac.folder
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
