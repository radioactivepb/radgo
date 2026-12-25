package netmon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
	"unsafe"
)

// The live tests compare the package with Get-NetConnectionProfile, the
// Network List Manager as PowerShell reads it and WinRT's connection cost
// on a real Windows:
//
//	RADLIB_NETMON_LIVE=1 go test ./radlib/sys/netmon -run TestLive -v
func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_NETMON_LIVE") != "1" {
		t.Skip("set RADLIB_NETMON_LIVE=1")
	}
}

// The script has no double quotes: they do not survive every command
// line.
const netScript = `$ProgressPreference='SilentlyContinue'; $ErrorActionPreference='Stop'
try { [Console]::OutputEncoding=[Text.Encoding]::UTF8 } catch {}
$o=@{}
try { $o.profiles=@(Get-NetConnectionProfile | ForEach-Object { @{alias=[string]$_.InterfaceAlias; v4=[string]$_.IPv4Connectivity; v6=[string]$_.IPv6Connectivity} }) } catch {}
try { $n=[Activator]::CreateInstance([Type]::GetTypeFromCLSID([Guid]'DCB00C01-570F-4A9B-8D69-199FDBA5723B')); $o.nlm=[int]$n.GetConnectivity() } catch {}
try { $null=[Windows.Networking.Connectivity.NetworkInformation,Windows.Networking.Connectivity,ContentType=WindowsRuntime]; $p=[Windows.Networking.Connectivity.NetworkInformation]::GetInternetConnectionProfile(); if ($p) { $c=$p.GetConnectionCost(); $o.cost=@{type=[string]$c.NetworkCostType; roaming=[bool]$c.Roaming; over=[bool]$c.OverDataLimit} } } catch {}
try { $o.routes=@(Get-NetRoute -DestinationPrefix '0.0.0.0/0','::/0' -ErrorAction SilentlyContinue | ForEach-Object { [string]$_.InterfaceAlias }) } catch {}
ConvertTo-Json -InputObject $o -Compress -Depth 4`

type winNet struct {
	Profiles *[]struct{ Alias, V4, V6 string }
	NLM      *uint32
	Cost     *struct {
		Type          string
		Roaming, Over bool
	}
	Routes []string
}

// compare returns what differs between st and what PowerShell saw.
func (w winNet) compare(st Status) (diffs []string) {
	diff := func(f string, a ...any) { diffs = append(diffs, fmt.Sprintf(f, a...)) }
	if w.Profiles != nil {
		internet, local := false, false
		for _, p := range *w.Profiles {
			internet = internet || p.V4 == "Internet" || p.V6 == "Internet"
			local = local || p.V4 == "LocalNetwork" || p.V6 == "LocalNetwork"
		}
		if (st.Connectivity == Full) != internet || st.Online != (internet || local) {
			diff("%+v, Get-NetConnectionProfile: internet %v, local network %v", st, internet, local)
		}
	}
	if w.NLM != nil {
		// NLM_CONNECTIVITY, as netlistmgr.h numbers it.
		c, want := *w.NLM, Status{Connectivity: None}
		switch {
		case c&(0x40|0x400) != 0: // internet
			want = Status{Online: true, Connectivity: Full}
		case c&(0x20|0x200) != 0: // local network
			want = Status{Online: true, Connectivity: Local}
		case c != 0:
			want = Status{Connectivity: Local}
		}
		if st.Online != want.Online || st.Connectivity != want.Connectivity {
			diff("%+v, the Network List Manager's %#x means %+v", st, c, want)
		}
	}
	if w.Cost != nil && st.Online {
		metered := w.Cost.Type == "Fixed" || w.Cost.Type == "Variable" || w.Cost.Roaming || w.Cost.Over
		if st.Metered != metered {
			diff("Metered %v, the connection cost is %+v", st.Metered, *w.Cost)
		}
	}
	return diffs
}

func TestLiveStatus(t *testing.T) {
	liveGate(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	var diffs []string
	for try := range 3 {
		if try > 0 {
			time.Sleep(3 * time.Second)
		}
		st, err := Check(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("Check: %+v; by the interfaces alone (the fallback): %+v", st, ifaceStatus())
		out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", netScript).Output()
		if err != nil {
			t.Logf("skipped: PowerShell: %v", err)
			return
		}
		t.Logf("PowerShell: %s", out)
		var w winNet
		if err := json.Unmarshal(bytes.TrimPrefix(bytes.TrimSpace(out), []byte("\ufeff")), &w); err != nil {
			t.Logf("skipped: PowerShell's answer: %v", err)
			return
		}
		if diffs = w.compare(st); diffs == nil {
			break
		}
	}
	for _, d := range diffs {
		t.Error(d)
	}
}

func TestLiveMonitor(t *testing.T) {
	liveGate(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	m, err := New(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, ok := m.src.(*nlmSource); !ok {
		t.Errorf("source is %T, want the Network List Manager", m.src)
	}
	st, err := Check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status() != st {
		t.Errorf("Monitor %+v, Check %+v", m.Status(), st)
	}

	// watch registers or silently leaves it to the poll: see which.
	watchersMu.Lock()
	n := len(watchers)
	watchersMu.Unlock()
	stop, err := watchIPInterfaces(func() {})
	if err != nil {
		t.Fatal(err)
	}
	watchersMu.Lock()
	registered := len(watchers) - n
	watchersMu.Unlock()
	stop()
	if registered != 1 {
		t.Error("NotifyIpInterfaceChange did not register")
	}

	// No interface may be changed here, but an initial notification
	// shows that the callback is called.
	called := make(chan struct{}, 1)
	watchersMu.Lock()
	key := nextWatch
	nextWatch++
	watchers[key] = func() {
		select {
		case called <- struct{}{}:
		default:
		}
	}
	watchersMu.Unlock()
	defer func() {
		watchersMu.Lock()
		delete(watchers, key)
		watchersMu.Unlock()
	}()
	var h uintptr
	r, _, _ := procNotifyIpInterfaceChg.Call(afUnspec, notifyCB, key, 1, uintptr(unsafe.Pointer(&h)))
	if r != 0 {
		t.Fatalf("NotifyIpInterfaceChange: %d", r)
	}
	defer procCancelMibChangeNotif2.Call(h)
	select {
	case <-called:
		t.Log("NotifyIpInterfaceChange called back")
	case <-time.After(5 * time.Second):
		t.Error("no initial notification from NotifyIpInterfaceChange")
	}

	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	closed := time.After(5 * time.Second)
	for open := true; open; {
		select {
		case _, open = <-m.Changes():
		case <-closed:
			t.Fatal("Changes not closed")
		}
	}
}
