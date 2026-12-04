package photos

import (
	"time"

	"gpix/internal/device"
	"gpix/internal/wire"
)

// Media is one item in the Photos library as reported by a list RPC. Only Key is
// required; the private schema may omit optional metadata, and a missing
// filename must never discard an otherwise confirmed object.
type Media struct {
	Key       string    // durable media key used by trash and download
	Filename  string    // original filename, when the server reports it
	Size      int64     // carrier size in bytes, when reported
	SHA1      string    // hex digest of the carrier, when reported
	MimeType  string
	Uploaded  time.Time
	AlbumKeys []string // album ids this item was filed under, when reported
}

// deviceWire returns the identity block embedded in upload and album
// protobufs: 3="Pixel XL", 4="Google", 5=28.
func deviceWire() []byte {
	return wire.Join(
		wire.String(3, device.Model),
		wire.String(4, device.Manufacturer),
		wire.Varint(5, device.DeviceType),
	)
}
