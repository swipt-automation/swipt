//go:build !darwin || !cgo

package device

func checkLogPredicate(string) error {
	return nil
}
