//go:build unix && !(darwin || linux || freebsd || openbsd || netbsd || dragonfly)

package term

func getWinsize(int) (Size, bool) {
	return Size{}, false
}
