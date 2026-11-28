package rux

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

// A thread can ask for a bigger (or smaller) guest: cpus and memory go to rox up as --cpus
// and --memory. Unset, rox's own defaults apply (and rux's --memory for containers), so a
// thread without them starts the same guest as before. A project can set defaults for both.

// memorySize matches what rox up --memory accepts (internal/rox/lifecycle.go memoryPattern).
var memorySize = regexp.MustCompile(`(?i)^[0-9]+[KMGT]$`)

// validResources checks a thread's or project's cpus and memory and normalizes memory
// (trimmed, upper-case unit). 0 cpus and "" memory mean unset.
func validResources(cpus int, memory string) (int, string, error) {
	if cpus < 0 {
		return 0, "", fmt.Errorf("cpus must be a positive whole number")
	}
	memory = strings.ToUpper(strings.TrimSpace(memory))
	if memory != "" && (!memorySize.MatchString(memory) || memoryBytes(memory) == 0) {
		return 0, "", fmt.Errorf("memory must be a size such as 8G or 512M")
	}
	return cpus, memory, nil
}

// memoryBytes is a size such as 8G in bytes; 0 if it isn't one.
func memoryBytes(size string) uint64 {
	if !memorySize.MatchString(size) {
		return 0
	}
	n, err := strconv.ParseUint(size[:len(size)-1], 10, 64)
	if err != nil {
		return 0
	}
	shift := map[byte]uint{'K': 10, 'M': 20, 'G': 30, 'T': 40}[strings.ToUpper(size)[len(size)-1]]
	if n > (^uint64(0))>>shift {
		return 0
	}
	return n << shift
}

// resourcesText describes a thread's guest size for list_threads and read_thread; "" when
// it uses the defaults.
func resourcesText(cpus int, memory string) string {
	var parts []string
	if cpus > 0 {
		parts = append(parts, fmt.Sprintf("%d CPUs", cpus))
	}
	if memory != "" {
		parts = append(parts, memory+" memory")
	}
	return strings.Join(parts, ", ")
}

// checkResources validates a new thread's cpus and memory: values the request sets must
// apply to the guest it gets.
func checkResources(req *createReq) error {
	var err error
	if req.CPUs, req.Memory, err = validResources(req.CPUs, req.Memory); err != nil {
		return &reqError{400, err.Error()}
	}
	if req.CPUs != 0 || req.Memory != "" {
		switch {
		case req.Guest != "":
			return &reqError{400, "cpus and memory size a new guest; they don't apply to an existing guest"}
		case req.Placement.Local:
			return &reqError{400, "cpus and memory size a guest; they don't apply to a thread run unsandboxed on the host"}
		case req.Runtime == "railway":
			return &reqError{400, "railway guests take no cpus or memory: Railway sizes sandboxes by plan"}
		}
	}
	return nil
}

// projectResources fills in a project's default cpus and memory where the request leaves
// them unset, for a new guest that can take them (not an existing guest, the host, or Railway).
func projectResources(req *createReq, proj *project) {
	if proj == nil || strings.TrimSpace(req.Guest) != "" || req.Placement.Local || strings.TrimSpace(req.Runtime) == "railway" {
		return
	}
	if req.CPUs == 0 {
		req.CPUs = proj.CPUs
	}
	if strings.TrimSpace(req.Memory) == "" {
		req.Memory = proj.Memory
	}
}

// checkFits fails a request this host can't give: more CPUs or memory than it has. Fly guests
// run elsewhere, so they aren't checked.
func (s *server) checkFits(runtime string, cpus int, memory string) error {
	if remoteRuntime(runtime) || (cpus == 0 && memory == "") {
		return nil
	}
	h := hostResources(s)
	if cpus > 0 && h.CPUs > 0 && cpus > h.CPUs {
		return &reqError{400, fmt.Sprintf("this authority (%s) has %d CPUs, fewer than the %d asked for", s.authName(), h.CPUs, cpus)}
	}
	if b := memoryBytes(memory); b > 0 && h.Mem > 0 && b > h.Mem {
		return &reqError{400, fmt.Sprintf("this authority (%s) has %s of memory, less than the %s asked for", s.authName(), gib(h.Mem), memory)}
	}
	return nil
}

// hostResources is the host a fit is checked against (it takes s.mu); tests replace it.
var hostResources = func(s *server) authapi.HostInfo { return s.localHost() }

func gib(b uint64) string {
	return strconv.FormatFloat(float64(b)/(1<<30), 'f', 1, 64) + "G"
}

// roxResourceArgs are rox up's flags for a thread's guest. A container gets the authority's
// --memory unless the thread sets its own; other runtimes get rox's defaults.
func roxResourceArgs(runtime string, cpus int, memory, serverMemory string) []string {
	var out []string
	if cpus > 0 {
		out = append(out, "--cpus", strconv.Itoa(cpus))
	}
	if memory == "" && runtime == "container" {
		memory = serverMemory
	}
	if memory != "" {
		out = append(out, "--memory", memory)
	}
	return out
}
