package main

// Anti-ban and anti-spam locks, enforced inside the bridge so no caller can
// bypass them: single instance, on-disk connect budget with a sticky halt
// marker, and a send guard limited to existing conversations. See GUARD.md.

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
)

const (
	guardLockAddr      = "127.0.0.1:18079"
	guardHaltFile      = "store/HALTED"
	guardConnectLog    = "store/connect-attempts.log"
	guardHistoryLog    = "store/connect-history.log"
	guardSendLog       = "store/send-attempts.log"
	maxConnectsPerHour = 3
	maxConnectsPerDay  = 10
	minSendInterval    = 30 * time.Second
	maxSendsPerDay     = 20
)

// guardInstanceLock stays referenced so the listener lives as long as the process.
var guardInstanceLock net.Listener

// acquireSingleInstance holds a loopback port; the OS frees it on any exit.
func acquireSingleInstance() error {
	l, err := net.Listen("tcp", guardLockAddr)
	if err != nil {
		return fmt.Errorf("another bridge instance already holds %s: %w", guardLockAddr, err)
	}
	guardInstanceLock = l
	return nil
}

func checkNotHalted() error {
	data, err := os.ReadFile(guardHaltFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", guardHaltFile, err)
	}
	return fmt.Errorf("bridge is halted, delete %s by hand after checking the phone. Reason: %s",
		guardHaltFile, strings.TrimSpace(string(data)))
}

// guardExit is swapped in tests.
var guardExit = os.Exit

// haltBridge writes the sticky marker and exits without any further network call.
func haltBridge(reason string) {
	line := fmt.Sprintf("%s %s\n", time.Now().Format(time.RFC3339), reason)
	_ = writeOwnerOnlyFile(guardHaltFile, []byte(line))
	fmt.Fprintf(os.Stderr, "HALTED: %s\n", reason)
	guardExit(3)
}

func readTimestamps(path string, since time.Time) ([]time.Time, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []time.Time
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		sec, err := strconv.ParseInt(strings.TrimSpace(sc.Text()), 10, 64)
		if err != nil {
			continue
		}
		if t := time.Unix(sec, 0); t.After(since) {
			out = append(out, t)
		}
	}
	return out, sc.Err()
}

// appendTimestamp rewrites path with the last 24h of entries plus now.
func appendTimestamp(path string, now time.Time) error {
	kept, err := readTimestamps(path, now.Add(-24*time.Hour))
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, t := range kept {
		b.WriteString(strconv.FormatInt(t.Unix(), 10) + "\n")
	}
	b.WriteString(strconv.FormatInt(now.Unix(), 10) + "\n")
	return writeOwnerOnlyFile(path, []byte(b.String()))
}

func countSince(ts []time.Time, since time.Time) int {
	n := 0
	for _, t := range ts {
		if t.After(since) {
			n++
		}
	}
	return n
}

var connectMu sync.Mutex

// connectBudgetWait returns how long until a connect fits the budget (0 = now).
func connectBudgetWait(ts []time.Time, now time.Time) time.Duration {
	var wait time.Duration
	if recent := lastN(ts, now.Add(-time.Hour), maxConnectsPerHour); recent != nil {
		wait = recent.Add(time.Hour).Sub(now)
	}
	if len(ts) >= maxConnectsPerDay {
		// The oldest entry that must age out to bring the day back under the cap.
		oldest := ts[len(ts)-maxConnectsPerDay]
		if w := oldest.Add(24 * time.Hour).Sub(now); w > wait {
			wait = w
		}
	}
	if wait < 0 {
		return 0
	}
	return wait
}

// lastN returns the entry that must age out of the window starting at since
// for the window to hold fewer than n entries, or nil when it already does.
func lastN(ts []time.Time, since time.Time, n int) *time.Time {
	var in []time.Time
	for _, t := range ts {
		if t.After(since) {
			in = append(in, t)
		}
	}
	if len(in) < n {
		return nil
	}
	return &in[len(in)-n]
}

// reserveConnect records the attempt when it fits the budget. Over budget it
// records nothing and returns the wait: exhausting the budget is not a ban
// signal, so it must not leave the sticky halt marker behind.
func reserveConnect(now time.Time) (bool, time.Duration) {
	connectMu.Lock()
	defer connectMu.Unlock()
	ts, err := readTimestamps(guardConnectLog, now.Add(-24*time.Hour))
	if err != nil {
		haltBridge(fmt.Sprintf("cannot read connect log: %v", err))
		return false, 0
	}
	if wait := connectBudgetWait(ts, now); wait > 0 {
		return false, wait
	}
	if err := appendTimestamp(guardConnectLog, now); err != nil {
		haltBridge(fmt.Sprintf("cannot write connect log: %v", err))
		return false, 0
	}
	return true, 0
}

// guardSleep is swapped in tests.
var guardSleep = time.Sleep

// recordHistory appends one dated line to the permanent connect history.
// The budget log keeps only 24h of bare timestamps; this one keeps the reason
// and the outcome of every attempt so an incident can be read afterwards.
func recordHistory(reason, outcome string) {
	f, err := os.OpenFile(guardHistoryLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot write %s: %v\n", guardHistoryLog, err)
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "%s\t%s\t%s\n", time.Now().Format(time.RFC3339), reason, outcome)
}

// guardedConnect is the only allowed path to client.Connect(). Over budget it
// sleeps, without any network call, until the budget frees a slot. reason
// names what asked for the connect and lands in the history log.
func guardedConnect(client *whatsmeow.Client, reason string) error {
	for {
		ok, wait := reserveConnect(time.Now())
		if ok {
			err := client.Connect()
			outcome := "ok"
			if err != nil {
				outcome = "error: " + err.Error()
			}
			recordHistory(reason, outcome)
			return err
		}
		if wait <= 0 {
			return fmt.Errorf("connect refused by guard")
		}
		recordHistory(reason, "budget exhausted, waiting "+wait.Round(time.Second).String())
		fmt.Fprintf(os.Stderr, "connect budget exhausted (%d/hour, %d/day), waiting %s\n",
			maxConnectsPerHour, maxConnectsPerDay, wait.Round(time.Second))
		guardSleep(wait + time.Second)
	}
}

var sendMu sync.Mutex

// allowSend records the attempt before the send, so a failed send still counts.
func allowSend(store *MessageStore, chatJID string) error {
	return allowSendAt(store, chatJID, time.Now())
}

func allowSendAt(store *MessageStore, chatJID string, now time.Time) error {
	sendMu.Lock()
	defer sendMu.Unlock()

	var one int
	if err := store.db.QueryRow(
		"SELECT 1 FROM messages WHERE chat_jid = ? AND is_from_me = 0 LIMIT 1", chatJID,
	).Scan(&one); err != nil {
		return fmt.Errorf("send refused: %s has never written to this account, only replies to existing conversations are allowed", chatJID)
	}

	ts, err := readTimestamps(guardSendLog, now.Add(-24*time.Hour))
	if err != nil {
		return fmt.Errorf("send refused: cannot read send log: %v", err)
	}
	if len(ts) >= maxSendsPerDay {
		return fmt.Errorf("send refused: daily cap reached (%d in 24h)", maxSendsPerDay)
	}
	if len(ts) > 0 {
		last := ts[len(ts)-1]
		if wait := minSendInterval - now.Sub(last); wait > 0 {
			return fmt.Errorf("send refused: last send %s ago, wait %s", now.Sub(last).Round(time.Second), wait.Round(time.Second))
		}
	}
	if err := appendTimestamp(guardSendLog, now); err != nil {
		return fmt.Errorf("send refused: cannot write send log: %v", err)
	}
	return nil
}

// keepAliveDeadAfter matches whatsmeow's KeepAliveMaxFailTime: past this the
// socket is treated as dead and the bridge reconnects through the budget.
const keepAliveDeadAfter = 3 * time.Minute
