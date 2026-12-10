package patch

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// EPSSUrgent is the exploit probability at or above which a CVE counts as
// urgent, the same rule as the P1 priority in vuln-report.sh.
const EPSSUrgent = 0.10

// Fleet's vulnerability job downloads these into its databases path.
const (
	kevFile  = "known_exploited_vulnerabilities.json"
	epssFile = "epss_scores-current.csv"
)

// vulnFeeds answers "is this CVE urgent?" from the CISA KEV catalogue and the
// EPSS scores Fleet already keeps on disk. Fleet Free does not surface these.
// Without the files (no path, or not downloaded yet) nothing is urgent.
type vulnFeeds struct {
	dir string
	ttl time.Duration

	mu       sync.Mutex
	loadedAt time.Time
	kev      map[string]KEVEntry
	epss     map[string]float64 // only entries at or above EPSSUrgent
}

type KEVEntry struct {
	DateAdded string `json:"date_added"`
	DueDate   string `json:"due_date"`
	Product   string `json:"product"`
}

// Urgency explains why a CVE is urgent.
type Urgency struct {
	CVE  string    `json:"cve"`
	KEV  *KEVEntry `json:"kev,omitempty"`
	EPSS float64   `json:"epss,omitempty"`
}

func newVulnFeeds(dir string) *vulnFeeds {
	return &vulnFeeds{dir: dir, ttl: 30 * time.Minute}
}

func (v *vulnFeeds) refresh(now time.Time) {
	if v.dir == "" || (!v.loadedAt.IsZero() && now.Sub(v.loadedAt) < v.ttl) {
		return
	}
	v.loadedAt = now
	if kev, err := loadKEV(filepath.Join(v.dir, kevFile)); err == nil {
		v.kev = kev
	}
	if epss, err := loadEPSS(filepath.Join(v.dir, epssFile), EPSSUrgent); err == nil {
		v.epss = epss
	}
}

// urgent returns why the CVE is urgent, if it is.
func (v *vulnFeeds) urgent(cve string, now time.Time) (Urgency, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh(now)
	u := Urgency{CVE: cve}
	if k, ok := v.kev[cve]; ok {
		k := k
		u.KEV = &k
	}
	if e, ok := v.epss[cve]; ok {
		u.EPSS = e
	}
	return u, u.KEV != nil || u.EPSS > 0
}

func loadKEV(path string) (map[string]KEVEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var doc struct {
		Vulnerabilities []struct {
			CVE           string `json:"cveID"`
			VendorProject string `json:"vendorProject"`
			Product       string `json:"product"`
			DateAdded     string `json:"dateAdded"`
			DueDate       string `json:"dueDate"`
		} `json:"vulnerabilities"`
	}
	if err := json.NewDecoder(f).Decode(&doc); err != nil {
		return nil, err
	}
	out := make(map[string]KEVEntry, len(doc.Vulnerabilities))
	for _, v := range doc.Vulnerabilities {
		out[v.CVE] = KEVEntry{DateAdded: v.DateAdded, DueDate: v.DueDate, Product: strings.TrimSpace(v.VendorProject + " " + v.Product)}
	}
	return out, nil
}

// loadEPSS keeps only scores at or above min, so the map stays small.
func loadEPSS(path string, min float64) (map[string]float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]float64{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "CVE-") {
			continue
		}
		parts := strings.SplitN(line, ",", 3)
		if len(parts) < 2 {
			continue
		}
		score, err := strconv.ParseFloat(parts[1], 64)
		if err == nil && score >= min {
			out[parts[0]] = score
		}
	}
	return out, sc.Err()
}

// compareVersions compares dotted versions numerically where it can
// ("10.0.26300.10248" > "10.0.26300.9974"), falling back to text per part.
func compareVersions(a, b string) int {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '-' || r == '_' || r == ' ' })
	}
	pa, pb := split(a), split(b)
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y string
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		nx, ex := strconv.ParseUint(x, 10, 64)
		ny, ey := strconv.ParseUint(y, 10, 64)
		switch {
		case ex == nil && ey == nil:
			if nx != ny {
				if nx < ny {
					return -1
				}
				return 1
			}
		case x == "": // "1.2" < "1.2.1", but "1.0" > "1.0-beta"
			if ey != nil {
				return 1
			}
			return -1
		case y == "":
			if ex != nil {
				return -1
			}
			return 1
		case ex == nil:
			return 1 // numbers sort after text ("1.0" > "1.0-beta")
		case ey == nil:
			return -1
		default:
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
		}
	}
	return 0
}
