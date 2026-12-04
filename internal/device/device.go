// Package device holds the immutable Pixel identity this tool presents to
// Google. Every constant here is protocol surface: changing one changes how the
// request is attributed upstream, so they are compiled in rather than configurable.
package device

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// Model and Manufacturer populate the device block embedded in upload and
	// album protobufs ("3":"Pixel XL", "4":"Google", "5":28).
	Model        = "Pixel XL"
	Manufacturer = "Google"
	DeviceType   = 28

	Build        = "PQ2A.190205.001"
	Android      = "9"
	SDK          = "33"     // oauth2 exchange sdk_version
	SDKLegacy    = "17"     // ac2dm exchange sdk_version
	Locale       = "en_US"
	Country      = "us"
	PlayServices = "240913000"
	Cronet       = "127.0.6510.5"
	PhotosApp    = "49029607" // maps to com.google.android.apps.photos on Play

	PhotosPackage = "com.google.android.apps.photos"
	// PhotosSig is the APK signing certificate digest Google expects from the
	// Photos client; PlaySig is the Play Store signature used during the ac2dm
	// exchange. Neither is a secret.
	PhotosSig = "24bb24c05e47e0aefa68a58a766179d9b613a600"
	PlaySig   = "38918a453d07199354f8b19af05ec6562ced5788"

	PhotosScopes = "oauth2:openid https://www.googleapis.com/auth/mobileapps.native https://www.googleapis.com/auth/photos.native"
)

// UserAgent is the Cronet UA the Photos Android client sends. The embedded app
// version must match the build number photosdata RPCs are keyed to.
func UserAgent() string {
	return fmt.Sprintf(
		"%s/%s (Linux; U; Android %s; %s; %s; Build/%s; Cronet/%s) (gzip)",
		PhotosPackage, PhotosApp, Android, Locale, Model, Build, Cronet,
	)
}

// AuthUserAgent is used for the two oauth2 exchanges.
func AuthUserAgent() string {
	return fmt.Sprintf("GoogleAuth/1.4 (%s %s); gzip", Model, Build)
}

// NewAndroidID returns a stable 64-bit hex device identifier for this machine.
// On first login it generates a random ID via crypto/rand and persists it under
// the user config directory so re-logins on the same PC reuse the same device
// instead of creating duplicate Pixel XL entries in the Google account.
func NewAndroidID() (string, error) {
	if cfgDir, err := os.UserConfigDir(); err == nil {
		idFile := filepath.Join(cfgDir, "PixelVault", "device_id")
		if raw, rerr := os.ReadFile(idFile); rerr == nil {
			if id := strings.TrimSpace(string(raw)); ValidAndroidID(id) {
				return id, nil
			}
		}
		var b [8]byte
		if _, rerr := rand.Read(b[:]); rerr != nil {
			return "", fmt.Errorf("device: generate android id: %w", rerr)
		}
		id := hex.EncodeToString(b[:])
		if merr := os.MkdirAll(filepath.Dir(idFile), 0o700); merr == nil {
			_ = os.WriteFile(idFile, []byte(id+"\n"), 0o600)
		}
		return id, nil
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("device: generate android id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// ValidAndroidID reports whether id is 16 lowercase hex characters.
func ValidAndroidID(id string) bool {
	if len(id) != 16 || id != strings.ToLower(id) {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}
