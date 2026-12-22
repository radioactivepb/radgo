//go:build windows

package sound

// onPropertyValueChanged is the last method of IMMNotificationClient. Its
// PROPERTYKEY of 20 bytes is passed by value: five words on the stack.
func onPropertyValueChanged(this, id, k0, k1, k2, k3, k4 uintptr) uintptr {
	return endpointChanged(this, changedList)
}
