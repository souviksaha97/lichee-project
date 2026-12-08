package main

// Phone alerts via ntfy: "You left, the Globe is still on" with buttons that switch it off.
// The buttons publish to a second (command) topic that the board listens to, so they work
// from anywhere, not just on the home WiFi. Only "off" commands are accepted, so someone
// who learns the command topic can at most switch things off.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

var notif *notifier

type notifier struct {
	c    Config
	http *http.Client
}

func newNotifier(c Config) *notifier {
	if c.NtfyTopic == "" {
		return nil
	}
	return &notifier{c: c, http: &http.Client{Timeout: 15 * time.Second}}
}

type ntfyAction struct{ label, body string }

func (n *notifier) send(title, msg, tags string, actions []ntfyAction) error {
	if n == nil {
		return nil
	}
	req, _ := http.NewRequest("POST", n.c.NtfyServer+"/"+n.c.NtfyTopic, strings.NewReader(msg))
	req.Header.Set("Title", title)
	if tags != "" {
		req.Header.Set("Tags", tags)
	}
	if len(actions) > 0 && n.c.NtfyCmdTopic != "" {
		parts := []string{}
		for _, a := range actions[:min(3, len(actions))] { // ntfy allows 3 buttons
			parts = append(parts, fmt.Sprintf("http, %s, %s/%s, method=POST, body=%s, clear=true",
				a.label, n.c.NtfyServer, n.c.NtfyCmdTopic, a.body))
		}
		req.Header.Set("Actions", strings.Join(parts, "; "))
	}
	resp, err := n.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("ntfy: %s", resp.Status)
	}
	return nil
}

// leftAlert runs when you leave: tells you which plugs are still on.
func (n *notifier) leftAlert(pool *bulbPool) {
	if n == nil || !settings.get().LeftAlert {
		return
	}
	on := []bulbState{}
	rules := settings.get().PlugRules
	for _, p := range n.c.Plugs {
		if rules[p].LeaveOff {
			continue // it switches itself off: nothing to warn about
		}
		if s := pool.state(p, "plug"); s.Online && s.On {
			on = append(on, s)
		}
	}
	if len(on) == 0 {
		return
	}
	names := []string{}
	actions := []ntfyAction{}
	for _, s := range on {
		names = append(names, s.Name)
		actions = append(actions, ntfyAction{"Switch off " + s.Name, "off " + s.Host})
	}
	if len(on) > 1 {
		actions = append([]ntfyAction{{"Switch all off", "off all"}}, actions...)
	}
	verb := "is"
	if len(on) > 1 {
		verb = "are"
	}
	msg := fmt.Sprintf("%s %s still on.", joinNames(names), verb)
	if err := n.send("You left home", msg, "house,electric_plug", actions); err != nil {
		log.Printf("left alert: %v", err)
		return
	}
	activity.logf("Sent phone alert: %s", msg)
}

func joinNames(n []string) string {
	switch len(n) {
	case 0:
		return ""
	case 1:
		return n[0]
	default:
		return strings.Join(n[:len(n)-1], ", ") + " and " + n[len(n)-1]
	}
}

// listen follows the command topic and executes "off <host>" / "off all".
func (n *notifier) listen(pool *bulbPool) {
	if n == nil || n.c.NtfyCmdTopic == "" {
		return
	}
	since := fmt.Sprint(time.Now().Unix())
	client := &http.Client{} // streaming: no overall timeout
	for {
		resp, err := client.Get(fmt.Sprintf("%s/%s/json?since=%s", n.c.NtfyServer, n.c.NtfyCmdTopic, since))
		if err != nil {
			log.Printf("ntfy listen: %v", err)
			time.Sleep(30 * time.Second)
			continue
		}
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			var m struct {
				ID      string `json:"id"`
				Event   string `json:"event"`
				Time    int64  `json:"time"`
				Message string `json:"message"`
			}
			if json.Unmarshal(sc.Bytes(), &m) != nil || m.Event != "message" {
				continue
			}
			since = m.ID // resume after this message if the stream drops
			n.command(pool, strings.TrimSpace(m.Message))
		}
		resp.Body.Close()
		time.Sleep(5 * time.Second)
	}
}

func (n *notifier) command(pool *bulbPool, cmd string) {
	touchInteraction()
	if cmd == "water done" { // the reminder's Done button
		drankWater("phone")
		return
	}
	target, ok := strings.CutPrefix(cmd, "off ")
	if !ok {
		log.Printf("ntfy: ignored command %q", cmd)
		return
	}
	hosts := []string{}
	for _, p := range n.c.Plugs {
		if target == "all" || target == p {
			hosts = append(hosts, p)
		}
	}
	names := []string{}
	for _, h := range hosts {
		s := pool.state(h, "plug")
		if _, err := pool.call(h, "set_device_info", map[string]any{"device_on": false}); err == nil && s.Online {
			if s.On {
				names = append(names, s.Name)
			}
		}
	}
	if len(names) > 0 {
		habitLog("plug off (phone)", joinNames(names))
	}
	if len(names) == 0 {
		return
	}
	activity.logf("%s switched off from your phone", joinNames(names))
	n.send("Switched off", joinNames(names)+" switched off.", "white_check_mark", nil)
}
