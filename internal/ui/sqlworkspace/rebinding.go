package sqlworkspace

func (s *State) profileExists(id int64) bool {
	if s.deps.Profiles == nil {
		return id > 0
	}
	for _, p := range s.deps.Profiles() {
		if p.ID == id {
			return true
		}
	}
	return false
}

// Rebind changes presentation scope only. A new lease requires explicit recovery.
func (s *State) Rebind(d *Document, profile int64) {
	if d == nil || d.closed || d.queryBusy() || !d.recoveryNeeded || !s.profileExists(profile) {
		return
	}
	if d.queryLanguage != "" && s.deps.QueryDialect != nil && s.deps.QueryDialect(profile) != d.queryLanguage {
		d.err = queryLanguageMismatch().Error()
		s.report(d.err)
		return
	}
	s.dispose(d)
	d.profileID, d.catalog, d.namespaceSchema = 0, "", ""
	d.recoveryProfile = profile
	s.applyQueryDialect(d, profile)
	d.recoveryCatalog, d.recoveryNamespaceSchema = "", d.recoverySchema
	if s.deps.Namespace != nil {
		n := s.deps.Namespace(profile, d.recoverySchema)
		d.recoveryCatalog, d.recoveryNamespaceSchema = n.Catalog, n.Schema
	}
	if d.queryRecovery == nil {
		d.result = nil
	}
	d.plan, d.ordinaryReading, d.explainReading = nil, nil, nil
	d.err = ""
}
