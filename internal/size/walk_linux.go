//go:build linux

package size

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func (w *walker) dirFast(path, rel string, skip bool) {
	f, err := os.Open(path)
	if err != nil {
		if !os.IsNotExist(err) {
			w.unread.Add(1)
		}
		return
	}
	fd := int(f.Fd())
	names, err := f.Readdirnames(-1)
	if err != nil {
		w.unread.Add(1)
	}
	var subdirs []struct {
		p, r string
		skip bool
	}
	var st unix.Stat_t
	for _, name := range names {
		if name == ".git" {
			w.repo.Store(true)
		}
		if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if err == unix.ENOSYS {
				f.Close()
				w.dirGeneric(path, rel, skip)
				return
			}
			continue
		}
		r := name
		if rel != "" {
			r = rel + "/" + name
		}
		isDir := st.Mode&unix.S_IFMT == unix.S_IFDIR
		entrySkip := skip || (w.opts.SkipNewest != nil && w.opts.SkipNewest(r, isDir))
		alloc := st.Blocks * 512
		if isDir {
			if uint64(st.Dev) != w.dev && st.Dev != 0 {
				continue
			}
			w.alloc.Add(alloc)
			subdirs = append(subdirs, struct {
				p, r string
				skip bool
			}{filepath.Join(path, name), r, entrySkip})
			continue
		}
		nlink := uint64(st.Nlink)
		if nlink > 1 {
			id := fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}
			w.mu.Lock()
			l := w.links[id]
			if l != nil {
				l.seen++
				w.mu.Unlock()
				continue
			}
			w.links[id] = &link{nlink: nlink, seen: 1}
			w.linkLen[id] = alloc
			w.mu.Unlock()
		}
		w.alloc.Add(alloc)
		w.files.Add(1)
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			continue
		}
		if !entrySkip {
			ns := st.Mtim.Sec*1e9 + st.Mtim.Nsec
			for {
				cur := w.newest.Load()
				if ns <= cur || w.newest.CompareAndSwap(cur, ns) {
					break
				}
			}
		}
	}
	f.Close()

	for _, sd := range subdirs {
		select {
		case w.sem <- struct{}{}:
			w.wg.Add(1)
			go func(p, r string, sk bool) {
				defer func() { <-w.sem; w.wg.Done() }()
				w.dirFast(p, r, sk)
			}(sd.p, sd.r, sd.skip)
		default:
			w.dirFast(sd.p, sd.r, sd.skip)
		}
	}
}
