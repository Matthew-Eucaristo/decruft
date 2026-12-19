//go:build !darwin && !linux

package size

func (w *walker) dirFast(path string, skip bool) {
	w.dirGeneric(path, skip)
}
