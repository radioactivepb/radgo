package widget

import (
	"git.radon.win/radon/radgo/internal/intlplain"
	"git.radon.win/radon/radgo/radlib/intl/datetime"
	"git.radon.win/radon/radgo/radlib/intl/message"
	"git.radon.win/radon/radgo/radlib/intl/number"
)

// The formatters of the intl packages for the widgets' own texts, which show
// no currencies, units and names of time zones: an app that doesn't either
// is some megabytes smaller without the tables for them. Not for what an
// app's options may ask for.

func plainNumber(tag string, o number.Options) (*number.Formatter, error) {
	return asPlain[*number.Formatter](intlplain.Number(tag, o))
}

func plainDate(tag string, o datetime.Options) (*datetime.Formatter, error) {
	return asPlain[*datetime.Formatter](intlplain.Date(tag, o))
}

func plainMessage(tag string, o message.Options) (*message.Formatter, error) {
	return asPlain[*message.Formatter](intlplain.Message(tag, o))
}

func asPlain[F any](f any, err error) (F, error) {
	if err != nil {
		var none F
		return none, err
	}
	return f.(F), nil
}
