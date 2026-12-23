//go:build !linux

package observation

func discoverRunningExecutableOS() (string, bool) {
	return "", false
}
