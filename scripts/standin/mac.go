package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// A mac is a folder that stands in for this Mac: a Bear, its settings, and
// programs that bear-bridge runs instead of those of macOS.
type mac struct {
	folder string
	now    map[string]string
}

func newMac(folder string) *mac { return &mac{folder: folder, now: map[string]string{}} }

func (m *mac) app() string { return filepath.Join(m.folder, "Bear.app", "Contents", "MacOS") }

// change takes bear (fine, closed, missing), lock, pro, sync and sleep (on, off;
// the first three also unknown). "opens" switches the browser off: pages then go
// into the file opened.txt.
func (m *mac) change(to url.Values) error {
	for k := range to {
		m.now[k] = to.Get(k)
	}
	closed := filepath.Join(m.folder, "closed")
	hidden := filepath.Join(m.folder, "No Bear.app")
	app := filepath.Join(m.folder, "Bear.app")
	var failed error
	if to.Has("bear") { // otherwise it stays as it is: bear-bridge may have started it
		_ = os.Remove(closed)
		_ = os.Rename(hidden, app)
		switch to.Get("bear") {
		case "closed":
			failed = os.WriteFile(closed, nil, 0o600)
		case "missing":
			failed = os.Rename(app, hidden)
		}
	}

	setting := func(key, value string) string { return "<key>" + key + "</key>" + value }
	date := func(d time.Duration) string {
		return "<date>" + time.Now().Add(d).UTC().Format(time.RFC3339) + "</date>"
	}
	prefs, group := "", ""
	switch m.now["pro"] {
	case "on":
		prefs += setting("SFCurrentSubscriptionProductID", "<string>made-up-product</string>") + setting("SFSyncEnabledUntilDate", date(90*24*time.Hour))
	case "off":
		prefs += setting("SFCurrentSubscriptionProductID", "<string>made-up-product</string>") + setting("SFSyncEnabledUntilDate", date(-90*24*time.Hour))
	}
	switch m.now["sync"] {
	case "on":
		prefs += setting("SFLastSyncDate", date(-time.Minute))
	case "off":
		prefs += setting("SFLastSyncDate", date(-time.Minute)) + setting("SFSyncDisabledByUser", "<true/>")
	}
	switch m.now["lock"] {
	case "on":
		group = setting("applicationLockingEnabled", "<true/>")
	case "off":
		group = setting("applicationLockingEnabled", "<false/>")
	}
	minutes := 0
	if m.now["sleep"] == "on" {
		minutes = 10
	}
	open := "/usr/bin/open \"$@\""
	if m.now["browser"] == "off" {
		open = "echo \"$@\" >> '" + filepath.Join(m.folder, "opened.txt") + "'"
	}
	const plist = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>%s</dict></plist>`
	for path, f := range map[string]struct {
		text string
		mode os.FileMode
	}{
		"Library/Containers/net.shinyfrog.bear/Data/Library/Preferences/net.shinyfrog.bear.plist":                        {fmt.Sprintf(plist, prefs), 0o600},
		"Library/Group Containers/9K33E3U3T4.net.shinyfrog.bear/Library/Preferences/9K33E3U3T4.net.shinyfrog.bear.plist": {fmt.Sprintf(plist, group), 0o600},
		"bin/pmset": {fmt.Sprintf("#!/bin/sh\necho 'AC Power:'\necho ' sleep                %d'\n", minutes), 0o700},
		"bin/pgrep": {"#!/bin/sh\n[ ! -e '" + closed + "' ]\n", 0o700},
		"bin/open":  {"#!/bin/sh\n[ \"$1\" = -g ] && exec rm -f '" + closed + "'\n" + open + "\n", 0o700},
	} {
		path = filepath.Join(m.folder, path)
		failed = errors.Join(failed, os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(f.text), f.mode))
	}
	return failed
}
