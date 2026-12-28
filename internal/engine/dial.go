package engine

import "routelatch/internal/contract"

// validateDialDestination rejects anything that must never reach a dial. Port 0
// means "not stated" in Destination and is only valid while parsing.
func validateDialDestination(dst contract.Destination) error {
	bad := func(message string) error {
		return &contract.Failure{
			Kind:        contract.InvalidDestination,
			Path:        contract.PathLocal,
			Op:          "engine.dial",
			Destination: dst,
			Message:     message,
		}
	}
	switch dst.Kind {
	case contract.DestDomain:
		if dst.Host == "" {
			return bad("destination host is missing")
		}
	case contract.DestIP:
		if !dst.Addr.IsValid() || dst.Addr.IsUnspecified() {
			return bad("destination address is not usable")
		}
	default:
		return bad("destination kind is not dialable")
	}
	if dst.Port == 0 {
		return bad("destination port is missing")
	}
	return nil
}
