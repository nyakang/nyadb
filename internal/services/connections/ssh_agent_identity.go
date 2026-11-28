package connections

// SSHAgentIdentity is public metadata returned by an agent identity request.
// It contains no private key and does not authorize a signing operation.
type SSHAgentIdentity struct {
	Fingerprint string
	Algorithm   string
	Comment     string
}
