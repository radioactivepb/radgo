package dbus_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
)

// Call a method on a service and read a property.
func ExampleClient_Call() {
	bus, err := dbus.SessionClient()
	if err != nil {
		log.Fatal(err)
	}
	defer bus.Close()
	ctx := context.Background()
	vs, err := bus.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "ListNames", "")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(vs[0].([]string))
	features, _ := bus.GetProperty(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "Features")
	fmt.Println(features)
}

// Listen for a signal from a well-known name; the Client follows the
// name to whichever connection owns it.
func ExampleClient_Subscribe() {
	bus, err := dbus.SessionClient()
	if err != nil {
		log.Fatal(err)
	}
	defer bus.Close()
	stop, err := bus.Subscribe(context.Background(), dbus.Match{
		Sender: "org.freedesktop.Notifications",
		Iface:  "org.freedesktop.Notifications",
		Member: "NotificationClosed",
	}, func(m *dbus.Message) {
		vs, _ := m.Values()
		fmt.Println("closed:", vs[0], "reason:", vs[1])
	})
	if err != nil {
		log.Fatal(err)
	}
	defer stop()
}

// Serve an object with a method and a property under a well-known name.
func ExampleClient_Export() {
	bus, err := dbus.SessionClient()
	if err != nil {
		log.Fatal(err)
	}
	defer bus.Close()
	count := int32(0)
	bus.Export("/com/example/Counter", "com.example.Counter", &dbus.Interface{
		Methods: map[string]dbus.Method{
			"Increment": {In: "i", Out: "i", Call: func(_ *dbus.Message, args []any) ([]any, error) {
				count += args[0].(int32)
				return []any{count}, nil
			}},
		},
		Props: map[string]dbus.Prop{
			"Count": {Sig: "i", Get: func() any { return count }},
		},
	})
	if _, err := bus.RequestName(context.Background(), "com.example.Counter", dbus.NameFlagDoNotQueue); err != nil {
		log.Fatal(err)
	}
	<-bus.Done()
}
