package patch

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/fleetdm/fleet/v4/ledo/patch/migrations"
	"github.com/fleetdm/fleet/v4/server/fleet"
	eu "github.com/fleetdm/fleet/v4/server/platform/endpointer"
	platform_mysql "github.com/fleetdm/fleet/v4/server/platform/mysql"
	"github.com/fleetdm/fleet/v4/server/service/middleware/auth"
	"github.com/fleetdm/fleet/v4/server/service/schedule"
	"github.com/go-kit/kit/endpoint"
)

// ConfigEnv names the environment variable holding the policy file's path.
const ConfigEnv = "LEDO_PATCH_CONFIG"

// CronName is the module's job in Fleet's cron framework (cron_stats).
const CronName = "ledo_patch"

// Deps is what serve.go hands the module.
type Deps struct {
	DS         fleet.Datastore
	DB         *platform_mysql.DBConnections
	Logger     *slog.Logger
	VulnDBPath string // Fleet's vulnerabilities.databases_path
	ConfigPath string // defaults to $LEDO_PATCH_CONFIG
}

// Module is the patch module as serve.go sees it.
type Module struct {
	svc *Service
	ds  fleet.Datastore
}

// New prepares the module. It never fails Fleet's startup: if its own tables
// cannot be prepared it logs the error, the API reports it, and the jobs
// idle. The lockdown applies regardless (see Wrap).
func New(ctx context.Context, d Deps) *Module {
	logger := d.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	logger = logger.With("component", "ledo-patch")
	path := d.ConfigPath
	if path == "" {
		path = os.Getenv(ConfigEnv)
	}
	s := &Service{
		ds:      d.DS,
		feeds:   newVulnFeeds(d.VulnDBPath),
		logger:  logger,
		now:     time.Now,
		cfgPath: path,
	}
	az, err := newAuthorizer()
	if err != nil {
		// The policy is embedded and tested; this is a build defect.
		panic(err)
	}
	s.az = az
	if d.DB == nil || d.DB.Primary == nil {
		s.initErr = errNoDB
	} else {
		s.st = newStore(d.DB.Primary, d.DB.Replica)
		if err := migrations.Up(ctx, d.DB.Primary.DB); err != nil {
			s.initErr = err
			logger.ErrorContext(ctx, "ledo patch: preparing tables failed; Updates is unavailable", "err", err)
		}
	}
	s.config() // log the config outcome at startup
	return &Module{svc: s, ds: d.DS}
}

type moduleError string

func (e moduleError) Error() string { return string(e) }

const errNoDB = moduleError("no database connection")

// Wrap applies the lockdown to Fleet's service. Call it on the service that
// serves HTTP and cron alike.
func (m *Module) Wrap(svc fleet.Service) fleet.Service { return Wrap(svc) }

// Routes returns the module's HTTP routes, authenticated like Fleet's own
// feature routes (API-only users stay subject to their endpoint limits).
func (m *Module) Routes(svc fleet.Service) eu.HandlerRoutesFunc {
	mw := endpoint.Middleware(func(next endpoint.Endpoint) endpoint.Endpoint {
		return auth.AuthenticatedUser(svc, auth.APIOnlyEndpointCheck(next))
	})
	return routes(m.svc, mw)
}

// StartCron starts the module's job: collect results every minute, and look
// for due scheduled actions every hour. Fleet's cron lock keeps it to one
// instance.
func (m *Module) StartCron(ctx context.Context, instanceID string) {
	s := schedule.New(ctx, CronName, instanceID, time.Minute, m.ds, m.ds,
		schedule.WithLogger(m.svc.logger),
		schedule.WithJob("collect", m.svc.Collect),
		schedule.WithJob("schedule", m.svc.Schedule),
	)
	s.Start()
}

// Service exposes the module service, for tests.
func (m *Module) Service() *Service { return m.svc }
