//go:build !darwin

package service

func registerBundled(Scope, string) error   { return ErrUnsupported }
func unregisterBundled(Scope, string) error { return ErrUnsupported }
func openLoginItems() error                 { return ErrUnsupported }
func queryBundled(Scope, string) (BundleStatus, error) {
	return BundleNotRegistered, ErrUnsupported
}
