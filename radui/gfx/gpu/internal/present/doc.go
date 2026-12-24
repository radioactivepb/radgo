// Package present shows a GPU canvas's pictures in a Wayland window. Each
// picture is copied on the card to a dma-buf that the compositor reads, so
// no pixel passes through the app's memory. It is for Linux and empty
// elsewhere.
package present
