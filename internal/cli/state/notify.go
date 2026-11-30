package state

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/nklmilojevic/runwall/internal/cli/config"
)

// NotificationPayload is ready to be emitted via terminal escape sequence and/or command.
type NotificationPayload struct {
	Title string
	Body  string
}

// Notifier deduplicates and dispatches notifications according to [notifications].
type Notifier struct {
	seen map[string]time.Time
}

// NewNotifier creates a Notifier.
func NewNotifier() *Notifier {
	return &Notifier{seen: make(map[string]time.Time)}
}

// Prepare filters events against notification settings, focus state, and deduplication,
// returning at most one summary payload (when >3 events) or individual payloads (<=3).
func (n *Notifier) Prepare(cfg config.NotificationsConfig, filterNotify, focused, focusKnown bool, events []ActivityEvent, now time.Time) []NotificationPayload {
	if !cfg.Enabled || !filterNotify || cfg.Backend == "none" {
		return nil
	}
	if cfg.OnlyWhenUnfocused && focusKnown && focused {
		return nil
	}

	// Expire old dedup keys after 30 minutes.
	for k, at := range n.seen {
		if now.Sub(at) > 30*time.Minute {
			delete(n.seen, k)
		}
	}

	var kept []ActivityEvent
	for _, ev := range events {
		if !eventEnabled(cfg, ev.Kind) {
			continue
		}
		dedupKey := ev.ItemKey + ":" + string(ev.Kind) + ":" + ev.Detail
		if _, dup := n.seen[dedupKey]; dup {
			continue
		}
		n.seen[dedupKey] = now
		kept = append(kept, ev)
	}
	if len(kept) == 0 {
		return nil
	}
	if len(kept) > 3 {
		return []NotificationPayload{{
			Title: "runwall-cli",
			Body:  fmt.Sprintf("%d updates across your tabs", len(kept)),
		}}
	}
	out := make([]NotificationPayload, 0, len(kept))
	for _, ev := range kept {
		out = append(out, NotificationPayload{
			Title: fmt.Sprintf("runwall: %s", ev.ItemKey),
			Body:  fmt.Sprintf("%s — %s", ev.Detail, ev.Title),
		})
	}
	return out
}

func eventEnabled(cfg config.NotificationsConfig, k EventKind) bool {
	switch k {
	case EventNewPR:
		return cfg.OnNewPR
	case EventApproval:
		return cfg.OnApproval
	case EventComment:
		return cfg.OnNewComment
	case EventCIChange:
		return cfg.OnCIChange
	case EventMerged, EventClosed:
		return cfg.OnMergedOrClosed
	case EventRunFailure:
		return cfg.OnRunFailure
	default:
		return false
	}
}

// TerminalSequence builds an OSC 9 / OSC 777 / bell escape sequence for Bubble Tea's tea.Raw.
func TerminalSequence(backend string, bell bool, payloads []NotificationPayload) string {
	if len(payloads) == 0 {
		return ""
	}
	var b strings.Builder
	for _, p := range payloads {
		t := sanitizeOSC(p.Title)
		body := sanitizeOSC(p.Body)
		switch backend {
		case "osc9":
			fmt.Fprintf(&b, "\x1b]9;%s: %s\x07", t, body)
		case "osc777":
			fmt.Fprintf(&b, "\x1b]777;notify;%s;%s\x07", t, body)
		case "auto":
			if runtime.GOOS == "darwin" {
				fmt.Fprintf(&b, "\x1b]9;%s: %s\x07", t, body)
			} else {
				fmt.Fprintf(&b, "\x1b]777;notify;%s;%s\x07", t, body)
			}
		}
	}
	if bell {
		b.WriteByte('\a')
	}
	return b.String()
}

// RunCommand executes the user's configured notification command with shell-quoted {title} and {body}.
func RunCommand(ctx context.Context, tmpl string, payloads []NotificationPayload) error {
	for _, p := range payloads {
		cmdStr := strings.ReplaceAll(tmpl, "{title}", ShellQuote(p.Title))
		cmdStr = strings.ReplaceAll(cmdStr, "{body}", ShellQuote(p.Body))
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := exec.CommandContext(tctx, "sh", "-c", cmdStr).Run()
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

// ShellQuote wraps s in POSIX single quotes so arbitrary PR titles cannot execute shell code.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func sanitizeOSC(s string) string {
	s = strings.ReplaceAll(s, "\x1b", " ")
	s = strings.ReplaceAll(s, "\x07", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.ReplaceAll(s, ";", ":")
}
