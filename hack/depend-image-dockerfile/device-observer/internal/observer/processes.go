package observer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var containerCgroup = regexp.MustCompile(`(?:docker[-/]|libpod[-/]|cri-containerd-|crio-)([a-f0-9]{64})`)
var podCgroup = regexp.MustCompile(`pod([a-f0-9]{8}[-_][a-f0-9]{4}[-_][a-f0-9]{4}[-_][a-f0-9]{4}[-_][a-f0-9]{12})`)

// ProcessBindings reports open device files, not GPU computation or utilization.
// The distinction matters: initialization and management processes also open devices.
func ProcessBindings(ctx context.Context, proc, passwd string) ([]Binding, error) {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil, err
	}
	users, err := readUsers(passwd)
	if err != nil {
		return nil, err
	}
	hostNS, _ := os.Readlink(filepath.Join(proc, "1/ns/mnt"))
	out := []Binding{}
	denied := 0
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}
		root := filepath.Join(proc, e.Name())
		before, err := os.ReadFile(filepath.Join(root, "stat"))
		if err != nil {
			continue
		}
		fds, err := os.ReadDir(filepath.Join(root, "fd"))
		if err != nil {
			if errors.Is(err, os.ErrPermission) {
				denied++
			}
			continue
		}
		paths := map[string]bool{}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(root, "fd", fd.Name()))
			if errors.Is(err, os.ErrPermission) {
				denied++
				break
			}
			if err == nil && acceleratorMount(target) && !auxiliaryDevice(target) && target != "/dev" {
				paths[target] = true
			}
		}
		if len(paths) == 0 {
			continue
		}
		status, err := os.ReadFile(filepath.Join(root, "status"))
		if err != nil {
			continue
		}
		cgroup, err := os.ReadFile(filepath.Join(root, "cgroup"))
		if err != nil {
			return out, fmt.Errorf("read process cgroup: %w", err)
		}
		ns, _ := os.Readlink(filepath.Join(root, "ns/mnt"))
		after, err := os.ReadFile(filepath.Join(root, "stat"))
		if err != nil || processStart(before) != processStart(after) {
			continue
		}
		b := Binding{Source: "process", Kind: "device-open", PID: pid, Resource: "device-path", DeviceIDs: []string{}, Detail: "Process has open device files; compute activity is not measured"}
		for _, line := range strings.Split(string(status), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			if fields[0] == "Name:" {
				b.ProcessName = fields[1]
			}
			if fields[0] == "Uid:" && len(fields) >= 3 {
				b.UID = fields[1]
				b.EffectiveUID = fields[2]
				b.RunAs = users[b.EffectiveUID]
				if b.RunAs == "" {
					b.RunAs = "uid:" + b.EffectiveUID
				}
			}
		}
		login, err := os.ReadFile(filepath.Join(root, "loginuid"))
		if err == nil {
			b.LoginUID = strings.TrimSpace(string(login))
			if b.LoginUID == "4294967295" {
				b.LoginUID = ""
			} else {
				b.LoginUser = users[b.LoginUID]
			}
		}
		b.Scope, b.ContainerID, b.PodUID = processScope(string(cgroup), hostNS != "" && ns == hostNS)
		for p := range paths {
			b.Selectors = append(b.Selectors, p)
		}
		sort.Strings(b.Selectors)
		out = append(out, b)
	}
	if denied > 0 {
		return out, fmt.Errorf("permission denied reading %d process entries; process coverage is partial", denied)
	}
	return out, nil
}

func processScope(cgroup string, hostMount bool) (scope, container, pod string) {
	if m := containerCgroup.FindStringSubmatch(cgroup); m != nil {
		container = m[1]
	}
	if m := podCgroup.FindStringSubmatch(cgroup); m != nil {
		pod = strings.ReplaceAll(m[1], "_", "-")
	}
	if strings.Contains(cgroup, "kubepods") {
		return "kubernetes", container, pod
	}
	if strings.Contains(cgroup, "docker") && container != "" {
		return "docker", container, ""
	}
	if strings.Contains(cgroup, "libpod") && container != "" {
		return "podman", container, ""
	}
	if container != "" || strings.Contains(cgroup, "machine.slice") {
		return "unknown", container, ""
	}
	if hostMount || strings.Contains(cgroup, "user.slice") || strings.Contains(cgroup, "system.slice") {
		return "host", "", ""
	}
	return "unknown", "", ""
}

func processStart(stat []byte) string {
	end := strings.LastIndexByte(string(stat), ')')
	if end < 0 {
		return ""
	}
	fields := strings.Fields(string(stat[end+1:]))
	if len(fields) <= 19 {
		return ""
	}
	return fields[19]
}

func readUsers(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) >= 3 {
			out[f[2]] = f[0]
		}
	}
	return out, nil
}
