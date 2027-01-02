package setup

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"strings"

	"github.com/TobiasPrt/bear-bridge/internal/cloudflare"
	"github.com/TobiasPrt/bear-bridge/internal/config"
)

// places is where an address can be in this Cloudflare account.
type places struct {
	subdomain string // the account's name below workers.dev, or nothing
	zones     []cloudflare.Zone
}

// zoneOf finds the domain of an address.
func (p places) zoneOf(host string) (cloudflare.Zone, error) {
	best := cloudflare.Zone{}
	for _, z := range p.zones {
		if (host == z.Name || strings.HasSuffix(host, "."+z.Name)) && len(z.Name) > len(best.Name) {
			best = z
		}
	}
	if best.ID == "" {
		return best, errors.New("This domain is not in your Cloudflare account. Add it there first, or take the free address")
	}
	if host == best.Name || strings.Count(strings.TrimSuffix(host, "."+best.Name), ".") > 0 {
		return best, fmt.Errorf("The address must be exactly one level below %s: Cloudflare's free certificate covers only that", best.Name)
	}
	return best, nil
}

// The words for a made-up name below workers.dev.
var (
	nameFirst = strings.Fields("amber bright calm clever copper crimson dawn gentle golden green happy hidden kind little lively lucky mellow misty noble plain quiet rapid silver simple soft steady sunny swift warm wild")
	nameLast  = strings.Fields("bay birch brook cedar cloud cove field forest garden harbor hill lake lantern leaf maple meadow moon orchard path pebble pine pond ridge river shore spring star stone trail valley")
)

// freeName makes up a name for free addresses that nobody has. It says nothing
// about the owner, their Mac or their account. It is empty when every one it
// tried was taken.
func freeName(ctx context.Context, cf *cloudflare.Client, account string) string {
	for range 10 {
		name := fmt.Sprintf("%s-%s-%04d", nameFirst[rand.IntN(len(nameFirst))], nameLast[rand.IntN(len(nameLast))], rand.IntN(10000))
		if free, known := cf.SubdomainFree(ctx, account, name); free || !known {
			return name
		}
	}
	return ""
}

var errNameTaken = errors.New("That name is taken. Try another one")

// chooseAddress asks for the address and checks that nothing else uses it. made
// says that the account got its name below workers.dev here.
func (e *Env) chooseAddress(ctx context.Context, cf *cloudflare.Client, c *config.Config, before config.Config) (made bool, err error) {
	account := c.Cloudflare.AccountID
	var p places
	suggestion := "" // a free name, while the account has none
	look := func() error {
		err := e.waiting("address", "Look for addresses", func() (err error) {
			if p.subdomain, err = cf.Subdomain(ctx, account); err != nil {
				return err
			}
			if p.zones, err = cf.Zones(ctx, account); cloudflare.Forbidden(err) && !e.signedIn {
				err = nil // a token without the lines for a domain: a free address needs none
			}
			if err == nil && p.subdomain == "" && suggestion == "" {
				suggestion = freeName(ctx, cf, account)
			}
			return err
		})
		if err != nil {
			return e.explain("Address", err)
		}
		return nil
	}
	if err := look(); err != nil {
		return false, err
	}

	// check says whether the address can be used. An error of Cloudflare ends
	// the command, everything else leads to another answer.
	check := func(host string) error {
		if host = strings.ToLower(host); cloudflare.IsFree(host) {
			word, name := cloudflare.SplitFree(host)
			if !cloudflare.IsLabel(word) || !cloudflare.IsLabel(name) {
				return errors.New("Use small letters, digits and hyphens")
			}
			if p.subdomain != "" && name != p.subdomain {
				return fmt.Errorf("Your free addresses end in .%s.workers.dev", p.subdomain)
			}
		} else {
			word, _, _ := strings.Cut(host, ".")
			if !cloudflare.IsLabel(word) {
				return errors.New("Use small letters, digits and hyphens")
			}
			if _, err := p.zoneOf(host); err != nil {
				return err
			}
		}
		if host == before.Host && before.Cloudflare.AppID != "" {
			return errUnsure // ours; setup repairs it
		}
		zone, _ := p.zoneOf(host)
		sure := true
		err := e.waiting("address", "Look whether the address is free", func() error {
			// A name that the account does not have yet may be another's.
			if cloudflare.IsFree(host) && p.subdomain == "" {
				_, name := cloudflare.SplitFree(host)
				free, known := cf.SubdomainFree(ctx, account, name)
				if known && !free {
					return errNameTaken
				}
				sure = known
			}
			return cf.CheckDoor(ctx, cf.DoorOf(account, zone.ID, host), before.Cloudflare.AppID, before.Cloudflare.ServiceID)
		})
		if errors.Is(err, errNameTaken) {
			return err
		}
		var conflict *cloudflare.Conflict
		if errors.As(err, &conflict) {
			return fmt.Errorf("Already used. Try another word. (It is %s.)", conflict.What)
		}
		if err != nil {
			return problem{e.explain("Address", err)}
		}
		if !sure {
			return errUnsure
		}
		return nil
	}
	// nameFree is for the name alone. Only a clear "taken" refuses it.
	nameFree := func(name string) error {
		if !cloudflare.IsLabel(name) {
			return errors.New("Use small letters, digits and hyphens")
		}
		if free, known := cf.SubdomainFree(ctx, account, name); known && !free {
			return errNameTaken
		}
		return nil
	}

	why, taken := "", "" // the last address cannot be used, for a program
	for {
		var host string
		if e.App != nil {
			more := object{}
			if why != "" {
				more["error"] = why
			}
			if p.subdomain == "" {
				more["suggestion"] = suggestion
			}
			if taken != "" {
				more["taken"] = taken
			}
			why, taken = "", ""
			host, err = e.askAddressOfProgram(ctx, p, c.Host, more, check)
		} else {
			host, err = e.askAddress(ctx, p, c.Host, suggestion, nameFree, check)
		}
		if errors.Is(err, errAgain) {
			if err := look(); err != nil {
				return made, err
			}
			continue
		}
		if err != nil {
			return made, err
		}
		host = strings.ToLower(host)

		known := ""
		if host == before.Host {
			known = before.Cloudflare.AppID
		}
		earlier, err := cf.IsEarlier(ctx, account, host, known)
		if err != nil {
			return made, e.explain("Address", err)
		}
		if earlier && host != before.Host {
			answer, err := e.ask(ctx, question{
				ID: "take_over", Kind: kindChoice, Preset: "yes", Back: true,
				Text:    host + " belongs to an earlier bear-bridge. Use it for this Mac?",
				Options: []option{{"yes", "Yes. If the other Mac still runs bear-bridge, stop it there first"}, {"no", "No, choose another address"}},
			})
			if err != nil && !errors.Is(err, errBack) {
				return made, err
			}
			if answer != "yes" {
				continue
			}
		}
		if cloudflare.IsFree(host) {
			if _, name := cloudflare.SplitFree(host); p.subdomain == "" {
				err := e.waiting("address", "Create your name", func() error { return cf.CreateSubdomain(ctx, account, name) })
				if errors.Is(err, cloudflare.ErrNameTaken) {
					// Somebody was faster, or nobody could say before.
					suggestion = freeName(ctx, cf, account)
					why, taken = fmt.Sprintf("The name %q is taken. Try another one", name), name
					if suggestion != "" {
						why = fmt.Sprintf("The name %q is taken. Here is another one", name)
					}
					e.UI.Invalid(errors.New(why))
					continue
				}
				if err != nil {
					return made, e.explain("Address", err)
				}
				p.subdomain, made = name, true
			}
		}
		zone, _ := p.zoneOf(host)
		c.Host, c.Cloudflare.ZoneID = host, ""
		if !cloudflare.IsFree(host) {
			c.Cloudflare.ZoneID = zone.ID
		}
		e.done("address", "Address: %s", host)
		return made, nil
	}
}

// askAddressOfProgram is one question: an app has one page for it.
func (e *Env) askAddressOfProgram(ctx context.Context, p places, host string, extra object, check func(string) error) (string, error) {
	domains := []string{}
	for _, z := range p.zones {
		domains = append(domains, z.Name)
	}
	if host == "" && p.subdomain != "" {
		host = cloudflare.FreeHost("bear", p.subdomain)
	}
	more := object{"subdomain": p.subdomain, "domains": domains}
	maps.Copy(more, extra)
	return e.ask(ctx, question{ID: "address", Kind: kindAddress, Text: "Pick your address", Preset: host, Check: check, Again: true, More: more})
}

// askAddress asks a person, in up to three questions.
func (e *Env) askAddress(ctx context.Context, p places, host, suggestion string, nameFree, check func(string) error) (string, error) {
	q := question{ID: "address", Kind: kindChoice, Text: "Which address do you want for your notes?", Preset: "free"}
	if host != "" {
		q.Options, q.Preset = append(q.Options, option{"keep", "Keep " + host}), "keep"
	}
	free := "yourname"
	if p.subdomain != "" {
		free = p.subdomain
	}
	own := "On your own domain at Cloudflare"
	switch len(p.zones) {
	case 0:
		own += " (there is none in this account yet)"
	case 1:
		own += ", such as bear." + p.zones[0].Name
	}
	q.Options = append(q.Options, option{"free", "A free one, such as " + cloudflare.FreeHost("bear", free)}, option{"own", own})
	for {
		way, err := e.ask(ctx, q)
		if err != nil {
			return "", err
		}
		suffix := ""
		switch way {
		case "keep":
			if err := check(host); err != nil && !errors.Is(err, errUnsure) {
				if !invalid(err) {
					return "", err
				}
				e.UI.Invalid(err)
				continue
			}
			return host, nil
		case "free":
			name := p.subdomain
			if name == "" {
				name, err = e.ask(ctx, question{
					ID: "name", Kind: kindText, Preset: suggestion, Check: nameFree,
					Text: "Your name for free addresses, any name you like. All of them end in it, such as bear.yourname.workers.dev",
				})
				if err != nil {
					return "", err
				}
			}
			suffix = "." + name + ".workers.dev"
		case "own":
			if len(p.zones) == 0 {
				e.UI.Invalid(errors.New("No domain at Cloudflare yet. Add one there and run this again, or take the free address"))
				continue
			}
			domain := p.zones[0].Name
			if len(p.zones) > 1 {
				d := question{ID: "domain", Kind: kindChoice, Text: "Which domain?", Preset: domain}
				for _, z := range p.zones {
					d.Options = append(d.Options, option{z.Name, z.Name})
				}
				if domain, err = e.ask(ctx, d); err != nil {
					return "", err
				}
			}
			suffix = "." + domain
		}
		// The whole address is fine too.
		whole := func(word string) string {
			return strings.TrimSuffix(strings.ToLower(word), suffix) + suffix
		}
		word, err := e.ask(ctx, question{
			ID: "word", Kind: kindText, Preset: "bear", Text: "The word in front of " + suffix,
			Check: func(s string) error { return check(whole(s)) },
		})
		if err != nil {
			return "", err
		}
		return whole(word), nil
	}
}
