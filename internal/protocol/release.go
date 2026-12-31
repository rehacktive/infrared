package protocol

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"infrared/internal/secrets"
)

func TaggedImage(image string) bool {
	last := image[strings.LastIndex(image, "/")+1:]
	repo, tag, ok := strings.Cut(last, ":")
	return ok && repo != "" && tag != "" && !strings.HasPrefix(image, "-") && !strings.ContainsAny(image, "@ \t\r\n")
}

func Resolve(all []Release, name, version string) (Release, error) {
	var best Release
	for _, r := range all {
		if r.Name != name || (version != "" && version != r.Version) {
			continue
		}
		if best.Version == "" || CompareVersions(r.Version, best.Version) > 0 {
			best = r
		}
	}
	if best.Version == "" {
		return best, fmt.Errorf("nessuna release compatibile per %s %s", name, version)
	}
	return best, nil
}

func (r Release) ComponentType() string {
	if r.PasswordProtected {
		return "secret-password"
	}
	if r.Secret {
		return "secret"
	}
	return "file"
}

var (
	ErrPublished       = errors.New("già pubblicata")
	ErrContentMismatch = errors.New("dimensione o SHA-256 diversi da quelli dichiarati")
	ValidName          = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	ValidVersion       = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	ValidDigest        = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type Release struct {
	Name              string `json:"name"`
	Version           string `json:"version"`
	Size              int64  `json:"size"`
	SHA256            string `json:"sha256"`
	Image             string `json:"image,omitempty"`
	ImageID           string `json:"image_id,omitempty"`
	Secret            bool   `json:"secret,omitempty"`
	PasswordProtected bool   `json:"password_protected,omitempty"`
}

func (r Release) Validate() error {
	if r.PasswordProtected && !r.Secret {
		return secrets.ErrInvalidSecret
	}
	if !ValidName.MatchString(r.Name) || !ValidVersion.MatchString(r.Version) {
		return errors.New("nome o versione non validi, usa nome@1.2.3")
	}
	if r.Size <= 0 || !ValidDigest.MatchString(r.SHA256) {
		return errors.New("dimensione o SHA-256 non validi")
	}
	if r.Image != "" {
		if r.Secret {
			return secrets.ErrInvalidSecret
		}
		if !TaggedImage(r.Image) || !ValidDigest.MatchString(strings.TrimPrefix(r.ImageID, "sha256:")) || !strings.HasPrefix(r.ImageID, "sha256:") {
			return errors.New("immagine o ID Docker non valido")
		}
	} else if r.ImageID != "" {
		return errors.New("ID Docker senza immagine")
	}
	return nil
}

func CompareVersions(a, b string) int {
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := range left {
		x, _ := strconv.Atoi(left[i])
		y, _ := strconv.Atoi(right[i])
		if x != y {
			return x - y
		}
	}
	return 0
}
