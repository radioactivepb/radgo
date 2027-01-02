// Package intlplain gives RadUI's own texts formatters that lack the largest
// tables of the intl packages: the names of time zones (1.5 MB in a
// program), of currencies (0.8 MB) and of units. The linker leaves those out
// of an app that asks for none, which a widget that shows "3 of 12" or a day
// does not. They are not exported API of the intl packages, which fill the
// variables when they are initialised; nothing else may set them.
//
// What needs a missing table is an error.
package intlplain

// Number is number.New for any style but currencies and units: opts is a
// number.Options, the result a *number.Formatter.
var Number func(tag string, opts any) (any, error)

// Date is datetime.New for formats without the name of a time zone: opts is
// a datetime.Options, the result a *datetime.Formatter.
var Date func(tag string, opts any) (any, error)

// Message is message.New for patterns without dates, times, currencies and
// units: opts is a message.Options, the result a *message.Formatter.
var Message func(tag string, opts any) (any, error)
