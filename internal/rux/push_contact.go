package rux

// The VAPID contact: the "sub" of every push's JWT, which push services (Apple's in particular)
// use to reach whoever runs the sender. It's an authority setting, authority.json "push_contact",
// a mailto: address or an https: URL; unset, it's pushDefaultSubject.
//
//	GET /api/push/contact   authapi.PushContact
//	PUT /api/push/contact   {"contact"}: "" goes back to the default

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"strings"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

// normalizePushContact checks a contact: "mailto:you@example.com" (a bare address gets the
// mailto:) or an https URL. "" stays "".
func normalizePushContact(c string) (string, error) {
	c = strings.TrimSpace(c)
	if c == "" {
		return "", nil
	}
	if !strings.Contains(c, ":") && strings.Contains(c, "@") {
		c = "mailto:" + c
	}
	if addr, ok := strings.CutPrefix(c, "mailto:"); ok {
		a, err := mail.ParseAddress(addr)
		if err != nil || a.Address != addr || !strings.Contains(addr[strings.IndexByte(addr, '@')+1:], ".") {
			return "", fmt.Errorf("%q isn't an email address", addr)
		}
		return "mailto:" + addr, nil
	}
	if u, err := url.Parse(c); err == nil && u.Scheme == "https" && u.Host != "" {
		return c, nil
	}
	return "", fmt.Errorf("the contact must be mailto:ADDRESS or an https: URL, not %q", c)
}

// pushContact is the contact pushes are signed with now: the setting, else the default. It's
// read on every send, so a change applies at once.
func (s *server) pushContact() string {
	return cmpOr(loadAuthorityConfig(s.dataDir).PushContact, pushDefaultSubject)
}

func (s *server) pushContactInfo() authapi.PushContact {
	set := loadAuthorityConfig(s.dataDir).PushContact
	return authapi.PushContact{Contact: cmpOr(set, pushDefaultSubject), Default: set == ""}
}

func (s *server) handlePushContact(w http.ResponseWriter, r *http.Request) {
	writeJSONResp(w, 200, s.pushContactInfo())
}

func (s *server) handlePushContactUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct{ Contact string }
	if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil {
		httpErr(w, 400, "bad JSON")
		return
	}
	c, err := normalizePushContact(req.Contact)
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	if err := saveAuthoritySetting(s.dataDir, "push_contact", c); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSONResp(w, 200, s.pushContactInfo())
}

// authorityPushContact is rux authority push contact [CONTACT|--reset].
func authorityPushContact(args []string) {
	var info authapi.PushContact
	var err error
	switch {
	case len(args) == 0:
		err = callAuthority("GET", "/api/push/contact", nil, &info)
	case len(args) == 1 && args[0] == "--reset":
		err = callAuthority("PUT", "/api/push/contact", map[string]string{"contact": ""}, &info)
	case len(args) == 1:
		err = callAuthority("PUT", "/api/push/contact", map[string]string{"contact": args[0]}, &info)
	default:
		helpExit("authority", "push", "contact")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "rux:", err)
		os.Exit(1)
	}
	note := ""
	if info.Default {
		note = " (the default; set yours with rux authority push contact mailto:you@example.com)"
	}
	fmt.Printf("push contact: %s%s\n", info.Contact, note)
}
