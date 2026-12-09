//go:build !darwin && !linux

package size

func (w *walker) dirFast(path, rel string, skip bool) {
	w.dirGeneric(path, rel, skip)
}
