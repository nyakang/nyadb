package sqlworkspace

func queryRecoverySupported(lease Lease) bool {
	p, ok := lease.(interface{ SupportsQueryRecovery() bool })
	return ok && p.SupportsQueryRecovery()
}

// Only the original UI thread consumes the buffered completion. Disconnect
// retains it while parked; explicit recovery cannot run before acknowledgement.
func (s *State) finishQueryDisconnect(d *Document) {
	if !d.disconnectingQuery {
		return
	}
	d.disconnectingQuery = false
	s.dispose(d)
	d.profileID = 0
	d.database = ""
}
