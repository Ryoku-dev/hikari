package api

// peer is a client connection. The unix socket satisfies it, so the
// dispatcher, the event bus and every handler stay transport agnostic.
type peer interface {
	Write(p []byte) (int, error)
	Close() error
}
