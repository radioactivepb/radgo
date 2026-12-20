package netmon

import "testing"

func TestNLMStatus(t *testing.T) {
	for _, tc := range []struct {
		name       string
		conn, cost uint32
		want       Status
	}{
		{"disconnected", 0, 0, Status{Connectivity: None}},
		{"disconnected, cost ignored", 0, nlmCostVariable, Status{Connectivity: None}},
		{"internet over IPv4", nlmIPv4Internet | nlmIPv6NoTraffic, nlmCostUnrestricted, Status{Online: true, Connectivity: Full}},
		{"internet over IPv6 only", nlmIPv6Internet, 0, Status{Online: true, Connectivity: Full}},
		{"local network", nlmIPv4LocalNetwork, nlmCostUnrestricted, Status{Online: true, Connectivity: Local}},
		{"subnet only", nlmIPv4Subnet, 0, Status{Connectivity: Local}},
		{"no traffic", nlmIPv4NoTraffic | nlmIPv6NoTraffic, 0, Status{Connectivity: Local}},
		{"metered: fixed", nlmIPv4Internet, nlmCostFixed, Status{Online: true, Connectivity: Full, Metered: true}},
		{"metered: variable", nlmIPv4Internet, nlmCostVariable, Status{Online: true, Connectivity: Full, Metered: true}},
		{"metered: roaming", nlmIPv4Internet, nlmCostUnrestricted | nlmCostRoaming, Status{Online: true, Connectivity: Full, Metered: true}},
		{"metered: over the limit", nlmIPv4Internet, nlmCostUnrestricted | nlmCostOverDataLimit, Status{Online: true, Connectivity: Full, Metered: true}},
		{"congested is not metered", nlmIPv4Internet, nlmCostUnrestricted | nlmCostCongested, Status{Online: true, Connectivity: Full}},
	} {
		if got := nlmStatus(tc.conn, tc.cost); got != tc.want {
			t.Errorf("%s: nlmStatus(%#x, %#x) = %+v, want %+v", tc.name, tc.conn, tc.cost, got, tc.want)
		}
	}
}
