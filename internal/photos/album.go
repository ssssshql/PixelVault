package photos

import (
	"context"
	"fmt"
	"time"

	"gpix/internal/wire"
)

// albumRPCIDs lists the album-related RPCs this client uses. They live in the
// album file because they are only meaningful together with the album flow.
type albumRPC struct {
	Create string
	Add    string
	List   string
}

// Album is a Photos album identity.
type Album struct {
	Key   string // opaque album id reported by Photos
	Title string
}

// CreateAlbum creates an album seeded with one confirmed media key. Google
// requires at least one item when creating, which is why the album engine always
// uploads the first segment before creating the album for it.
func (c *Client) CreateAlbum(ctx context.Context, sess *Session, title string, seedMediaKey string) (Album, error) {
	if title == "" || seedMediaKey == "" {
		return Album{}, fmt.Errorf("photos: create album needs a title and one media key")
	}
	body := wire.Join(
		wire.String(1, title),
		wire.Varint(2, uint64(time.Now().Unix())),
		wire.Varint(3, 1),
		wire.Bytes(4, wire.Bytes(1, wire.String(1, seedMediaKey))),
		wire.Bytes(6, nil),
		wire.Bytes(7, wire.Varint(1, 3)),
		wire.Bytes(8, deviceWire()),
	)
	raw, err := c.authedRPC(ctx, sess, "create-album", c.ep.CreateAlbum, body, false)
	if err != nil {
		return Album{}, err
	}
	key, err := wire.RequireText("album key", raw, 1, 1)
	if err != nil {
		return Album{}, err
	}
	return Album{Key: key, Title: title}, nil
}

// AddToAlbum files confirmed media keys into an existing album, 500 per RPC.
func (c *Client) AddToAlbum(ctx context.Context, sess *Session, album Album, mediaKeys []string) error {
	if album.Key == "" {
		return fmt.Errorf("photos: add to album needs an album key")
	}
	seen := make(map[string]struct{}, len(mediaKeys))
	unique := mediaKeys[:0:0]
	for _, k := range mediaKeys {
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		unique = append(unique, k)
	}
	const batch = 500
	for start := 0; start < len(unique); start += batch {
		end := min(start+batch, len(unique))
		var media []byte
		for _, k := range unique[start:end] {
			media = append(media, wire.String(1, k)...)
		}
		body := wire.Join(
			media,
			wire.String(2, album.Key),
			wire.Bytes(5, wire.Varint(1, 2)),
			wire.Bytes(6, deviceWire()),
			wire.Varint(7, uint64(time.Now().Unix())),
		)
		if _, err := c.authedRPC(ctx, sess, "add-to-album", c.ep.AddToAlbum, body, false); err != nil {
			return err
		}
	}
	return nil
}
