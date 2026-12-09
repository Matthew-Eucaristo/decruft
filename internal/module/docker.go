package module

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
)

func Docker() Module {
	return Module{ID: "docker", Name: "Containers & VMs", Scan: scanDocker}
}

type dockerDF struct {
	Type, TotalCount, Active, Size, Reclaimable string
}

func scanDocker(ctx context.Context, env *Env) Result {
	var r Result
	if docker, err := env.LookPath("docker"); err == nil {
		out, err := env.Output(ctx, nil, docker, "system", "df", "--format", "{{json .}}")
		if err != nil {
			r.Warnings = append(r.Warnings, "Docker is installed but did not answer (is it running?); containers skipped")
		} else {
			r.Items = append(r.Items, parseDockerDF(env, docker, out, &r)...)
		}
	}

	if podman, err := env.LookPath("podman"); err == nil {
		if out, err := env.Output(ctx, nil, podman, "system", "df", "--format", "json"); err == nil {
			var rows []struct {
				Type        string `json:"Type"`
				Size        string `json:"Size"`
				Reclaimable string `json:"Reclaimable"`
			}
			if json.Unmarshal(out, &rows) == nil {
				var total, reclaim int64
				var parts []string
				for _, row := range rows {
					s, rc := parseSize(row.Size), parseSize(row.Reclaimable)
					if s > 0 {
						total += s
					}
					if strings.EqualFold(row.Type, "Local Volumes") {
						continue
					}
					if rc > 0 {
						reclaim += rc
						parts = append(parts, fmt.Sprintf("%s %s", strings.ToLower(row.Type), strings.TrimSpace(strings.Split(row.Reclaimable, "(")[0])))
					}
				}
				if reclaim > 0 {
					it, _ := build(env, spec{
						source: "docker", category: item.Containers, kind: "podman-system-prune",
						name:  "Podman: stopped containers, dangling images, build cache",
						argv:  []string{podman, "system", "prune", "--force"},
						level: item.Review, upTo: true,
						explain: "Removes stopped Podman containers, dangling images and unused networks. Volumes stay.",
						regen:   "podman build / podman pull (network)",
					}, strings.Join(parts, ","))
					it.Bytes, it.Frees = total, reclaim
					it.Note = "reclaimable per podman system df: " + strings.Join(parts, ", ")
					r.Items = append(r.Items, it)
				}
			}
		}
	}

	// Lightweight VM disk visibility (OrbStack, Colima, Lima, Rancher Desktop, Vagrant)
	for _, vm := range []struct {
		dir, kind, name, procName, how, explain string
	}{
		{filepath.Join(env.Home, ".colima", "_lima"), "colima-vm", "Colima VM disks", "limactl",
			"colima prune or colima delete (never delete VM disk files directly)", "Virtual machine disks backing Colima Docker/containerd."},
		{filepath.Join(env.Home, ".lima"), "lima-vm", "Lima VM instances", "limactl",
			"limactl list && limactl delete <instance>", "Linux virtual machine disks managed by Lima."},
		{filepath.Join(env.Home, "Library", "Group Containers", "HUAQ24HBR6.dev.orbstack", "data"), "orbstack-data", "OrbStack VM & container data", "OrbStack",
			"docker system prune / orb delete <machine> (managed by OrbStack)", "Containers, images and Linux machines inside OrbStack."},
		{filepath.Join(env.Home, ".vagrant.d", "boxes"), "vagrant-boxes", "Vagrant base boxes", "vagrant",
			"vagrant box list && vagrant box remove <name>", "Downloaded Vagrant VM base box images."},
	} {
		if !isDir(vm.dir) {
			continue
		}
		if it, ok := build(env, spec{
			source: "docker", category: item.Containers, kind: vm.kind, name: vm.name, path: vm.dir,
			level: item.Protected, explain: vm.explain,
		}); ok {
			it.Action = item.Action{Kind: item.Manual, How: vm.how}
			it.Add("vm_disk", item.Protected, "managed VM storage; use its own CLI to prune or delete instances")
			if ps := env.AnyRunning(vm.procName); len(ps) > 0 {
				it.Add("vm_running", item.Live, vm.procName+" is running ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	return r
}

func parseDockerDF(env *Env, docker string, out []byte, r *Result) []item.Item {
	var totalOther, reclaimOther, buildTotal, buildReclaim int64
	var otherParts []string
	for _, l := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		var d dockerDF
		if err := json.Unmarshal([]byte(l), &d); err != nil {
			r.Warnings = append(r.Warnings, "docker system df: unrecognised output; containers skipped")
			return nil
		}
		s, rc := parseSize(d.Size), parseSize(d.Reclaimable)
		if s < 0 || rc < 0 {
			r.Warnings = append(r.Warnings, "docker system df: unrecognised size "+d.Size)
			return nil
		}
		if d.Type == "Local Volumes" {
			totalOther += s
			continue
		}
		if d.Type == "Build Cache" {
			buildTotal += s
			buildReclaim += rc
			continue
		}
		totalOther += s
		reclaimOther += rc
		if rc > 0 {
			otherParts = append(otherParts, fmt.Sprintf("%s %s", strings.ToLower(d.Type), strings.TrimSpace(strings.Split(d.Reclaimable, "(")[0])))
		}
	}

	var items []item.Item
	if reclaimOther > 0 || buildReclaim > 0 {
		// Keep single unified `docker system prune --force` when containers/images exist so
		// existing expectations hold cleanly, OR offer safe `docker builder prune --force`
		// when ONLY build cache is reclaimable (zero stopped containers touched!).
		if reclaimOther == 0 && buildReclaim > 0 {
			it, _ := build(env, spec{
				source: "docker", category: item.Containers, kind: "docker-build-cache",
				name:  "Docker build cache",
				argv:  []string{docker, "builder", "prune", "--force"},
				level: item.Safe, upTo: true, regrows: true,
				explain: "Unused BuildKit layers cached from previous docker build runs. Containers, images and volumes stay.",
				regen:   "the next docker build",
			}, fmt.Sprintf("build:%d", buildReclaim))
			it.Bytes, it.Frees = buildTotal, buildReclaim
			if env.OS == "darwin" || env.OS == "windows" {
				it.Note = "Docker Desktop returns space from its VM disk gradually"
			}
			items = append(items, it)
			return items
		}

		total := totalOther + buildTotal
		reclaim := reclaimOther + buildReclaim
		parts := append([]string(nil), otherParts...)
		if buildReclaim > 0 {
			parts = append(parts, fmt.Sprintf("build cache %s", formatApprox(buildReclaim)))
		}
		it, _ := build(env, spec{
			source: "docker", category: item.Containers, kind: "docker-system-prune",
			name:  "Docker: stopped containers, dangling images, build cache",
			argv:  []string{docker, "system", "prune", "--force"},
			level: item.Review, upTo: true,
			explain: "Removes all stopped containers, unused networks, dangling images and unused build cache. Volumes and tagged images stay.",
			regen:   "docker build / docker pull (network)",
		}, strings.Join(parts, ","))
		it.Bytes, it.Frees = total, reclaim
		it.Note = "reclaimable per docker system df: " + strings.Join(parts, ", ")
		it.Add("stopped_containers", item.Review, "stopped containers are deleted with their writable layer")
		if env.OS == "darwin" || env.OS == "windows" {
			it.Note = joinNote(it.Note, "Docker Desktop returns the space from its VM disk gradually")
		}
		items = append(items, it)
	}
	return items
}

func formatApprox(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1fGB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1fMB", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.1fkB", float64(n)/1e3)
	}
	return fmt.Sprintf("%dB", n)
}
