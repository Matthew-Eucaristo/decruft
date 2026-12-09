//go:build darwin

package size

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	sysGetattrlistbulk   = 461
	attrCmnReturnedAttrs = 0x80000000
	attrCmnName          = 0x00000001
	attrCmnDevID         = 0x00000002
	attrCmnObjType       = 0x00000008
	attrCmnModTime       = 0x00000400
	attrCmnFileID        = 0x02000000
	attrFileLinkCount    = 0x00000001
	attrFileAllocSize    = 0x00000004
	vtypeReg             = 1
	vtypeDir             = 2
	bulkBufSize          = 64 * 1024
)

var bulkBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, bulkBufSize)
		return &b
	},
}

func (w *walker) dirFast(path, rel string, skip bool) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		if !os.IsNotExist(err) {
			w.unread.Add(1)
		}
		return
	}
	defer unix.Close(fd)

	al := attrList{
		bitmapCount: unix.ATTR_BIT_MAP_COUNT,
		common:      attrCmnReturnedAttrs | attrCmnName | attrCmnDevID | attrCmnObjType | attrCmnModTime | attrCmnFileID,
		file:        attrFileLinkCount | attrFileAllocSize,
	}
	flags := uintptr(unix.FSOPT_NOFOLLOW)
	if w.opts.CheckClones {
		al.fork = attrCmnExtPrivateSize
		flags |= unix.FSOPT_ATTR_CMN_EXTENDED
	}

	bp := bulkBufPool.Get().(*[]byte)
	buf := *bp
	defer bulkBufPool.Put(bp)

	for {
		n, _, errno := unix.Syscall6(
			sysGetattrlistbulk,
			uintptr(fd),
			uintptr(unsafe.Pointer(&al)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			flags,
			0,
		)
		if errno != 0 {
			if errno == unix.EINTR {
				continue
			}
			w.dirGeneric(path, rel, skip)
			return
		}
		count := int(n)
		if count == 0 {
			return
		}
		off := 0
		for i := 0; i < count && off+4 <= len(buf); i++ {
			entryLen := int(binary.LittleEndian.Uint32(buf[off : off+4]))
			if entryLen <= 0 || off+entryLen > len(buf) {
				break
			}
			w.parseBulkEntry(path, rel, skip, buf[off:off+entryLen])
			off += entryLen
		}
	}
}

func (w *walker) parseBulkEntry(parentPath, rel string, skip bool, rec []byte) {
	if len(rec) < 24 {
		return
	}
	retCommon := binary.LittleEndian.Uint32(rec[4:8])
	retFile := binary.LittleEndian.Uint32(rec[16:20])
	retFork := binary.LittleEndian.Uint32(rec[20:24])
	pos := 24

	var name string
	if retCommon&attrCmnName != 0 {
		if pos+8 > len(rec) {
			return
		}
		nameOff := int(int32(binary.LittleEndian.Uint32(rec[pos : pos+4])))
		nameLen := int(binary.LittleEndian.Uint32(rec[pos+4 : pos+8]))
		start := pos + nameOff
		end := start + nameLen
		if start < 0 || end > len(rec) || nameLen <= 0 {
			return
		}
		nb := rec[start:end]
		if len(nb) > 0 && nb[len(nb)-1] == 0 {
			nb = nb[:len(nb)-1]
		}
		name = string(nb)
		pos += 8
	}
	if name == "" || name == "." || name == ".." {
		return
	}

	var dev uint64
	if retCommon&attrCmnDevID != 0 && pos+4 <= len(rec) {
		dev = uint64(binary.LittleEndian.Uint32(rec[pos : pos+4]))
		pos += 4
	}
	var objType uint32
	if retCommon&attrCmnObjType != 0 && pos+4 <= len(rec) {
		objType = binary.LittleEndian.Uint32(rec[pos : pos+4])
		pos += 4
	}
	var mtimeNS int64
	if retCommon&attrCmnModTime != 0 && pos+16 <= len(rec) {
		sec := int64(binary.LittleEndian.Uint64(rec[pos : pos+8]))
		nsec := int64(binary.LittleEndian.Uint64(rec[pos+8 : pos+16]))
		mtimeNS = sec*1e9 + nsec
		pos += 16
	}
	var ino uint64
	if retCommon&attrCmnFileID != 0 && pos+8 <= len(rec) {
		ino = binary.LittleEndian.Uint64(rec[pos : pos+8])
		pos += 8
	}

	var nlink uint64 = 1
	if retFile&attrFileLinkCount != 0 && pos+4 <= len(rec) {
		nlink = uint64(binary.LittleEndian.Uint32(rec[pos : pos+4]))
		pos += 4
	}
	var alloc int64
	if retFile&attrFileAllocSize != 0 && pos+8 <= len(rec) {
		alloc = int64(binary.LittleEndian.Uint64(rec[pos : pos+8]))
		pos += 8
	}
	var priv int64
	hasPriv := false
	if retFork&attrCmnExtPrivateSize != 0 && pos+8 <= len(rec) {
		priv = int64(binary.LittleEndian.Uint64(rec[pos : pos+8]))
		hasPriv = true
	}

	if name == ".git" {
		w.repo.Store(true)
	}
	r := name
	if rel != "" {
		r = rel + "/" + name
	}
	isDir := objType == vtypeDir
	entrySkip := skip || (w.opts.SkipNewest != nil && w.opts.SkipNewest(r, isDir))

	if isDir {
		if dev != w.dev && dev != 0 {
			return
		}
		p := filepath.Join(parentPath, name)
		select {
		case w.sem <- struct{}{}:
			w.wg.Add(1)
			go func() {
				defer func() { <-w.sem; w.wg.Done() }()
				w.dirFast(p, r, entrySkip)
			}()
		default:
			w.dirFast(p, r, entrySkip)
		}
		return
	}

	if nlink > 1 {
		id := fileID{dev: dev, ino: ino}
		w.mu.Lock()
		l := w.links[id]
		if l != nil {
			l.seen++
			w.mu.Unlock()
			return
		}
		w.links[id] = &link{nlink: nlink, seen: 1}
		w.linkLen[id] = alloc
		w.mu.Unlock()
	}
	w.alloc.Add(alloc)
	w.files.Add(1)
	if objType != vtypeReg {
		return
	}
	if !entrySkip && mtimeNS > 0 {
		for {
			cur := w.newest.Load()
			if mtimeNS <= cur || w.newest.CompareAndSwap(cur, mtimeNS) {
				break
			}
		}
	}
	if nlink <= 1 && alloc > 0 && hasPriv && priv < alloc {
		w.shared.Add(alloc - priv)
	}
}
