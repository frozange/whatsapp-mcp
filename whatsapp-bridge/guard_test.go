package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// guardSandbox runs the test in a temp dir with a fake exit that records halts.
func guardSandbox(t *testing.T) *[]int {
	t.Helper()
	dir := t.TempDir()
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	if err := os.MkdirAll("store", 0o700); err != nil {
		t.Fatal(err)
	}
	var exits []int
	prev := guardExit
	guardExit = func(code int) { exits = append(exits, code) }
	t.Cleanup(func() { guardExit = prev })
	return &exits
}

func guardStore(t *testing.T, inboundChats ...string) *MessageStore {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE messages (id TEXT, chat_jid TEXT, is_from_me BOOLEAN)`); err != nil {
		t.Fatal(err)
	}
	// An outbound-only chat must not count as an existing conversation.
	if _, err := db.Exec(`INSERT INTO messages VALUES ('o1', 'outbound@s.whatsapp.net', 1)`); err != nil {
		t.Fatal(err)
	}
	for i, jid := range inboundChats {
		if _, err := db.Exec(`INSERT INTO messages VALUES (?, ?, 0)`, "i"+string(rune('a'+i)), jid); err != nil {
			t.Fatal(err)
		}
	}
	return &MessageStore{db: db}
}

func reserveOK(at time.Time) bool {
	ok, _ := reserveConnect(at)
	return ok
}

func TestConnectBudgetWaitsOnFourthAttemptWithinAnHour(t *testing.T) {
	exits := guardSandbox(t)
	// The log keeps whole seconds.
	now := time.Now().Truncate(time.Second)
	for i := 0; i < maxConnectsPerHour; i++ {
		if !reserveOK(now.Add(time.Duration(i) * time.Minute)) {
			t.Fatalf("attempt %d refused, budget is %d/hour", i+1, maxConnectsPerHour)
		}
	}
	ok, wait := reserveConnect(now.Add(10 * time.Minute))
	if ok {
		t.Fatal("fourth attempt within the hour was allowed")
	}
	// The first attempt (at now) ages out of the hour at now+1h, i.e. 50 min later.
	if wait != 50*time.Minute {
		t.Fatalf("expected a 50m wait, got %s", wait)
	}
	if len(*exits) != 0 {
		t.Fatalf("budget exhaustion must not halt: %v", *exits)
	}
	if err := checkNotHalted(); err != nil {
		t.Fatalf("budget exhaustion left a halt marker: %v", err)
	}
	// A refused attempt is not recorded, so it cannot extend its own wait.
	if !reserveOK(now.Add(time.Hour + time.Second)) {
		t.Fatal("slot not freed once the oldest attempt left the hour")
	}
}

func TestConnectBudgetWaitsPastDailyCap(t *testing.T) {
	exits := guardSandbox(t)
	start := time.Now().Truncate(time.Second).Add(-23 * time.Hour)
	for i := 0; i < maxConnectsPerDay; i++ {
		if !reserveOK(start.Add(time.Duration(i) * 2 * time.Hour)) {
			t.Fatalf("attempt %d refused before daily cap", i+1)
		}
	}
	at := start.Add(22*time.Hour + 30*time.Minute)
	ok, wait := reserveConnect(at)
	if ok {
		t.Fatal("attempt past the daily cap was allowed")
	}
	if want := start.Add(24 * time.Hour).Sub(at); wait != want {
		t.Fatalf("expected wait %s until the oldest attempt ages out, got %s", want, wait)
	}
	if len(*exits) != 0 {
		t.Fatalf("budget exhaustion must not halt: %v", *exits)
	}
}

func TestConnectBudgetForgetsAttemptsOlderThanADay(t *testing.T) {
	exits := guardSandbox(t)
	// A full daily cap, all older than 24h: none of it may count any more.
	old := time.Now().Add(-48 * time.Hour)
	for i := 0; i < maxConnectsPerDay; i++ {
		if !reserveOK(old.Add(time.Duration(i) * 2 * time.Hour)) {
			t.Fatalf("setup attempt %d refused", i+1)
		}
	}
	if !reserveOK(time.Now()) || len(*exits) != 0 {
		t.Fatalf("stale attempts still counted: %v", *exits)
	}
}

func TestHaltMarkerBlocksStartup(t *testing.T) {
	guardSandbox(t)
	if err := checkNotHalted(); err != nil {
		t.Fatalf("fresh store reported halted: %v", err)
	}
	haltBridge("device logged out by WhatsApp")
	if err := checkNotHalted(); err == nil || !strings.Contains(err.Error(), "logged out") {
		t.Fatalf("startup not blocked after halt: %v", err)
	}
}

func TestSingleInstanceLock(t *testing.T) {
	if err := acquireSingleInstance(); err != nil {
		t.Skipf("port busy on this machine: %v", err)
	}
	first := guardInstanceLock
	defer func() { _ = first.Close() }()
	if err := acquireSingleInstance(); err == nil {
		t.Fatal("second instance acquired the lock")
	}
	guardInstanceLock = first
}

func TestSendRefusedToChatWithoutInboundMessage(t *testing.T) {
	guardSandbox(t)
	store := guardStore(t, "friend@s.whatsapp.net")
	for _, jid := range []string{"stranger@s.whatsapp.net", "outbound@s.whatsapp.net"} {
		if err := allowSendAt(store, jid, time.Now()); err == nil {
			t.Fatalf("send to %s allowed without any inbound message", jid)
		}
	}
	if err := allowSendAt(store, "friend@s.whatsapp.net", time.Now()); err != nil {
		t.Fatalf("reply to existing conversation refused: %v", err)
	}
}

func TestSendIntervalAndDailyCap(t *testing.T) {
	guardSandbox(t)
	store := guardStore(t, "friend@s.whatsapp.net")
	jid := "friend@s.whatsapp.net"
	now := time.Now().Add(-20 * time.Hour)
	if err := allowSendAt(store, jid, now); err != nil {
		t.Fatal(err)
	}
	if err := allowSendAt(store, jid, now.Add(minSendInterval-time.Second)); err == nil {
		t.Fatal("second send inside the minimum interval was allowed")
	}
	for i := 1; i < maxSendsPerDay; i++ {
		if err := allowSendAt(store, jid, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("send %d refused below daily cap: %v", i+1, err)
		}
	}
	if err := allowSendAt(store, jid, now.Add(time.Hour)); err == nil {
		t.Fatal("send past the daily cap was allowed")
	}
}

func TestConnectHistoryIsAppendedWithReasonAndOutcome(t *testing.T) {
	guardSandbox(t)
	recordHistory("startup attempt 1/3", "ok")
	recordHistory("reconnect after keepalive timeout", "error: boom")
	data, err := os.ReadFile(guardHistoryLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 history lines, got %d: %q", len(lines), data)
	}
	f := strings.Split(lines[1], "\t")
	if len(f) != 3 || f[1] != "reconnect after keepalive timeout" || f[2] != "error: boom" {
		t.Fatalf("bad history line %q", lines[1])
	}
	if _, err := time.Parse(time.RFC3339, f[0]); err != nil {
		t.Fatalf("history line is not dated: %q", lines[1])
	}
}
