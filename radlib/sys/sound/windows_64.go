//go:build windows && !386

package sound

// onPropertyValueChanged is the last method of IMMNotificationClient. Its
// PROPERTYKEY is passed by value; on 64-bit Windows, where it is larger
// than a register, that is a pointer.
func onPropertyValueChanged(this, id, key uintptr) uintptr {
	return endpointChanged(this, changedList)
}
