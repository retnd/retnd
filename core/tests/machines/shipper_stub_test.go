package machines

import "testing"

type ShipperCopy struct{ From, To string }

type ShipperSpec struct {
	Image   string
	Args    []string
	Env     []string
	Network string
	Copies  []ShipperCopy
}

type Shipper struct{ id string }

func ReceiverURL(t *testing.T, port int) (url, network string) {
	t.Helper()
	t.Fatal("machines: ReceiverURL is not implemented")
	return "", ""
}

func StartShipper(t *testing.T, spec ShipperSpec) *Shipper {
	t.Helper()
	t.Fatal("machines: StartShipper is not implemented")
	return nil
}

func (s *Shipper) Logs(t *testing.T) string {
	t.Helper()
	t.Fatal("machines: Shipper.Logs is not implemented")
	return ""
}
