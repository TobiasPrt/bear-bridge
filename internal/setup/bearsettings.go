package setup

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/TobiasPrt/bear-bridge/internal/bear"
)

// Bear has no command that tells whether Bear Pro and iCloud sync are on, but it
// keeps them in its settings, and the app lock too. They are not documented, so
// a key that is missing or looks different means "unknown", never "fine". They
// are only read, and nothing of them is kept or shown.
//
// macOS protects them: it asks the owner first, or refuses until the owner
// allows it in System Settings. So they are read only with --bear-settings, when
// the owner wants it. Without it, this file says "unknown" and where to look.
const (
	bearPreferences      = "Library/Containers/net.shinyfrog.bear/Data/Library/Preferences/net.shinyfrog.bear.plist"
	bearGroupPreferences = "Library/Group Containers/9K33E3U3T4.net.shinyfrog.bear/Library/Preferences/9K33E3U3T4.net.shinyfrog.bear.plist"

	keyProduct = "SFCurrentSubscriptionProductID"
	keyUntil   = "SFSyncEnabledUntilDate"
	keySynced  = "SFLastSyncDate"
	keyNoSync  = "SFSyncDisabledByUser"
	keyLock    = "applicationLockingEnabled"
)

// syncedLately is how old the last sync may be, so that it says something about
// today.
const syncedLately = 7 * 24 * time.Hour

// Why a setting is unknown.
const (
	reasonNotAsked = "not_asked" // bear-bridge has not looked
	reasonRefused  = "refused"   // macOS did not let bear-bridge look
	reasonMissing  = "missing"   // Bear does not say it
)

// A bearSetting is what one of the settings has to be, and what it is.
type bearSetting struct {
	id, what, off, look string
	state, reason       string
}

// appLock says whether Bear's app lock is off, from what came of reading the
// notes. While the lock is switched on, Bear refuses everything, also when it is
// unlocked. So notes that can be read prove that it is off. Only when reading
// failed for another reason, Bear's settings can say more.
func (e *Env) appLock(ctx context.Context, read error) bearSetting {
	lock := bearSetting{id: "bear_lock", what: "Bear's app lock is off", off: "it is on",
		look: `in Bear's settings, under General, switch the lock off ("Lock at launch and when inactive")`}
	switch {
	case read == nil:
		lock.state = stateDone
	case errors.Is(read, bear.ErrAppLock):
		lock.state = stateFailed
	case e.ReadSettings:
		e.tell(lock.id, stateRunning, mayAsk, nil)
		group, err := e.preferences(ctx, bearGroupPreferences)
		lock.decide(err, group[keyLock] == "false", group[keyLock] == "true")
	default:
		lock.decide(errNotAsked, false, false)
	}
	return lock
}

// checkLock shows what appLock says. An unknown lock is for programs only: a
// person has just read that the lock may be why the notes cannot be read.
func (e *Env) checkLock(ctx context.Context, read error) { e.show(e.appLock(ctx, read), false) }

// bearSettings reads the other two settings. macOS may ask the owner first
// whether bear-bridge, or the program that runs it, may read the data of other
// apps. It waits for the answer.
func (e *Env) bearSettings(ctx context.Context, now time.Time) []bearSetting {
	var app map[string]string
	appErr := errNotAsked
	if e.ReadSettings {
		app, appErr = e.preferences(ctx, bearPreferences)
	}

	pro := bearSetting{id: "bear_pro", what: "Bear Pro is active", off: "it is not active", look: `in the menu Bear, choose "Purchase Bear Pro"`}
	until, err := time.Parse(time.RFC3339, app[keyUntil])
	pro.decide(appErr, err == nil && until.After(now) && app[keyProduct] != "", err == nil && !until.After(now))

	sync := bearSetting{id: "icloud", what: "iCloud sync is on", off: "it is off", look: "in Bear's settings, under Sync, switch it on"}
	synced, err := time.Parse(time.RFC3339, app[keySynced])
	off := app[keyNoSync]
	sync.decide(appErr, err == nil && now.Sub(synced) < syncedLately && (off == "" || off == "false"), off == "true")
	return []bearSetting{pro, sync}
}

var errNotAsked = errors.New("not asked to look")

func (s *bearSetting) decide(err error, on, off bool) {
	switch {
	case errors.Is(err, errNotAsked):
		s.state, s.reason = stateUnknown, reasonNotAsked
	case errors.Is(err, os.ErrPermission):
		s.state, s.reason = stateUnknown, reasonRefused
	case err == nil && on:
		s.state = stateDone
	case err == nil && off:
		s.state = stateFailed
	default:
		s.state, s.reason = stateUnknown, reasonMissing
	}
}

// preferences reads the texts, dates, numbers and switches of a settings file.
// The data and lists in it are left out.
func (e *Env) preferences(ctx context.Context, path string) (map[string]string, error) {
	path = filepath.Join(e.Home, path)
	f, err := os.Open(path) // tells a refusal from a missing file
	if err != nil {
		return nil, err
	}
	f.Close()
	data, err := e.Run(ctx, "/usr/bin/plutil", "-convert", "xml1", "-o", "-", path)
	if err != nil {
		return nil, err
	}
	return plistValues(data)
}

// plistValues returns the simple values on the top level of an XML plist.
func plistValues(data []byte) (map[string]string, error) {
	values, key, depth := map[string]string{}, "", 0
	d := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := d.Token()
		if err == io.EOF {
			return values, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			if depth++; depth != 3 { // plist, dict, then the keys and values
				continue
			}
			name := t.Name.Local
			if name == "dict" || name == "array" || name == "data" {
				key = ""
				continue
			}
			var text string
			if err := d.DecodeElement(&text, &t); err != nil {
				return nil, err
			}
			depth--
			switch {
			case name == "key":
				key = text
				continue
			case key == "":
			case name == "true" || name == "false":
				values[key] = name
			default:
				values[key] = text
			}
			key = ""
		case xml.EndElement:
			depth--
		}
	}
}

const mayAsk = "macOS may ask now whether this may read data of other apps. It looks only at Bear Pro, iCloud sync and the app lock."

// checkBearSettings says for Bear Pro and sync whether they are right. An
// unknown one is shown to a person only when there is something to do about it
// now.
func (e *Env) checkBearSettings(ctx context.Context, showUnknown bool) (failed, unknown int) {
	var list []bearSetting
	if e.ReadSettings {
		for _, id := range []string{"bear_pro", "icloud"} {
			e.tell(id, stateRunning, mayAsk, nil)
		}
	}
	func() {
		defer e.UI.Wait("Look at Bear's settings")()
		list = e.bearSettings(ctx, time.Now())
	}()
	if showUnknown && !e.ReadSettings {
		e.UI.Text("Check in Bear's settings: Bear Pro is active and iCloud sync is on.")
	}
	for _, s := range list {
		switch s.state {
		case stateFailed:
			failed++
		case stateUnknown:
			unknown++
		}
		e.show(s, showUnknown && e.ReadSettings)
	}
	return failed, unknown
}

func (e *Env) show(s bearSetting, warn bool) {
	switch s.state {
	case stateDone:
		e.done(s.id, "%s", s.what)
	case stateFailed:
		e.fail(s.id, s.what, errors.New(s.off), s.look)
	default:
		why := "Bear does not say it"
		if s.reason == reasonRefused {
			why = "macOS does not let bear-bridge look"
		}
		if warn {
			e.UI.Warn("Please check yourself: %s. %s. If it is not so, %s.", s.what, why, s.look)
		}
		e.tell(s.id, stateUnknown, s.what, object{"reason": s.reason, "fix": s.look})
	}
}
