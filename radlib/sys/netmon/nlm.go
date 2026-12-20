package netmon

// The Windows backend (windows.go) keeps the helpers that do not call
// Windows here, so they build and are tested everywhere.

// NLM_CONNECTIVITY flags.
const (
	nlmIPv4NoTraffic    = 0x0001
	nlmIPv6NoTraffic    = 0x0002
	nlmIPv4Subnet       = 0x0010
	nlmIPv4LocalNetwork = 0x0020
	nlmIPv4Internet     = 0x0040
	nlmIPv6Subnet       = 0x0100
	nlmIPv6LocalNetwork = 0x0200
	nlmIPv6Internet     = 0x0400
)

// NLM_CONNECTION_COST flags.
const (
	nlmCostUnrestricted  = 0x00001
	nlmCostFixed         = 0x00002
	nlmCostVariable      = 0x00004
	nlmCostOverDataLimit = 0x10000
	nlmCostCongested     = 0x20000
	nlmCostRoaming       = 0x40000
)

// nlmStatus maps the Network List Manager's connectivity and cost to a
// Status. Internet on either IP version is Full; a local network or
// subnet without it is Local, online only for a local network (a route
// off the machine). The connection is metered when its cost is fixed,
// variable, roaming or over the data limit, the rule Microsoft gives for
// apps.
func nlmStatus(conn, cost uint32) Status {
	var st Status
	switch {
	case conn&(nlmIPv4Internet|nlmIPv6Internet) != 0:
		st = Status{Online: true, Connectivity: Full}
	case conn&(nlmIPv4LocalNetwork|nlmIPv6LocalNetwork) != 0:
		st = Status{Online: true, Connectivity: Local}
	case conn&(nlmIPv4Subnet|nlmIPv6Subnet|nlmIPv4NoTraffic|nlmIPv6NoTraffic) != 0:
		st = Status{Connectivity: Local}
	default:
		return Status{Connectivity: None}
	}
	st.Metered = cost&(nlmCostFixed|nlmCostVariable|nlmCostRoaming|nlmCostOverDataLimit) != 0
	return st
}
