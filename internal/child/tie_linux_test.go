package child

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain lets the test binary act as a stand-in LiferCam: started with
// CHILD_TEST_PARENT set, it starts "sleep", tied or not, prints the sleep's pid
// and waits to be killed.
func TestMain(m *testing.M) {
	if mode := os.Getenv("CHILD_TEST_PARENT"); mode != "" {
		cmd := exec.Command("sleep", "60")
		if mode == "tied" {
			Tie(cmd)
		}
		if err := cmd.Start(); err != nil {
			os.Exit(3)
		}
		os.Stdout.WriteString(strconv.Itoa(cmd.Process.Pid) + "\n")
		select {}
	}
	os.Exit(m.Run())
}

// orphanAfterKill starts the stand-in parent, kills it with SIGKILL and says
// whether its child is still running a second later.
func orphanAfterKill(t *testing.T, mode string) bool {
	t.Helper()
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("no sleep program here")
	}
	parent := exec.Command(os.Args[0], "-test.run=^$")
	parent.Env = append(os.Environ(), "CHILD_TEST_PARENT="+mode)
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		parent.Process.Kill()
		t.Fatalf("the stand-in parent said nothing: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	parent.Process.Signal(syscall.SIGKILL)
	parent.Wait()
	running := false
	for i := 0; i < 20; i++ {
		time.Sleep(50 * time.Millisecond)
		// Signal 0 only asks whether the process is there. An orphan is
		// adopted by init and reaped there, so a dead one is gone, not a zombie
		// of ours.
		running = syscall.Kill(pid, 0) == nil && !zombie(pid)
		if !running {
			break
		}
	}
	if running {
		syscall.Kill(pid, syscall.SIGKILL)
	}
	return running
}

// zombie says whether the process has ended but not yet been reaped.
func zombie(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	return i >= 0 && i+2 < len(s) && s[i+2] == 'Z'
}

func TestATiedChildEndsWhenItsParentIsKilled(t *testing.T) {
	if orphanAfterKill(t, "tied") {
		t.Fatal("the tied child was still running a second after its parent was killed")
	}
}

func TestAnUntiedChildIsLeftRunning(t *testing.T) {
	// Shows the test can see the problem at all: without Tie the child goes on.
	if !orphanAfterKill(t, "loose") {
		t.Fatal("the untied child ended with its parent; the test cannot tell tied from untied here")
	}
}
