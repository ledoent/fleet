package patch

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	eu "github.com/fleetdm/fleet/v4/server/platform/endpointer"
	platform_http "github.com/fleetdm/fleet/v4/server/platform/http"
	"github.com/go-kit/kit/endpoint"
	kithttp "github.com/go-kit/kit/transport/http"
)

// Routes, all under /api/_version_/fleet/ledo/patch:
//
//	GET  me       what the signed-in user may do
//	GET  status   Windows hosts: ring, policy state, OS findings, urgent CVEs
//	GET  apps     allowlisted apps and the hosts that have them
//	GET  runs     history (?host_id=, ?source=manual|schedule, ?since=YYYY-MM-DD, ?limit=)
//	GET  config   the loaded policy file and what each ring writes
//	POST actions  run an action on hosts
const routePrefix = "/api/_version_/fleet/ledo/patch"

type handlerFunc func(ctx context.Context, request any, svc *Service) (platform_http.Errorer, error)

type patchEndpointer struct{ svc *Service }

func (e *patchEndpointer) CallHandlerFunc(f handlerFunc, ctx context.Context, request any, svc any) (platform_http.Errorer, error) {
	return f(ctx, request, svc.(*Service))
}

func (e *patchEndpointer) Service() any { return e.svc }

var _ eu.Endpointer[handlerFunc] = &patchEndpointer{}

func encodeResponse(ctx context.Context, w http.ResponseWriter, response any) error {
	return eu.EncodeCommonResponse(ctx, w, response, func(w http.ResponseWriter, response any) error {
		return json.NewEncoder(w).Encode(response)
	}, nil)
}

func makeDecoder(iface any, limit int64) kithttp.DecodeRequestFunc {
	return eu.MakeDecoder(iface, func(body io.Reader, req any) error {
		return json.NewDecoder(body).Decode(req)
	}, nil, nil, nil, nil, limit)
}

// routes registers the module's endpoints behind authMiddleware.
func routes(svc *Service, authMiddleware endpoint.Middleware) eu.HandlerRoutesFunc {
	return func(r *eu.Router, opts []kithttp.ServerOption) {
		ue := &eu.CommonEndpointer[handlerFunc]{
			EP:             &patchEndpointer{svc: svc},
			MakeDecoderFn:  makeDecoder,
			EncodeFn:       encodeResponse,
			Opts:           opts,
			AuthMiddleware: authMiddleware,
			Router:         r,
			Versions:       []string{"v1", "2022-04"},
		}
		ue.GET(routePrefix+"/me", meEndpoint, nil)
		ue.GET(routePrefix+"/status", statusEndpoint, nil)
		ue.GET(routePrefix+"/apps", appsEndpoint, nil)
		ue.GET(routePrefix+"/runs", runsEndpoint, runsRequest{})
		ue.GET(routePrefix+"/config", configEndpoint, nil)
		ue.POST(routePrefix+"/actions", actionsEndpoint, actionsRequest{})
	}
}

type errResponse struct {
	Err error `json:"error,omitempty"`
}

func (r errResponse) Error() error { return r.Err }

type meResponse struct {
	*Me
	Err error `json:"error,omitempty"`
}

func (r meResponse) Error() error { return r.Err }

func meEndpoint(ctx context.Context, _ any, svc *Service) (platform_http.Errorer, error) {
	me, err := svc.Me(ctx)
	return meResponse{Me: me, Err: err}, nil
}

type statusResponse struct {
	*Status
	Err error `json:"error,omitempty"`
}

func (r statusResponse) Error() error { return r.Err }

func statusEndpoint(ctx context.Context, _ any, svc *Service) (platform_http.Errorer, error) {
	st, err := svc.Status(ctx)
	return statusResponse{Status: st, Err: err}, nil
}

type appsResponse struct {
	Apps []AppStatus `json:"apps"`
	Err  error       `json:"error,omitempty"`
}

func (r appsResponse) Error() error { return r.Err }

func appsEndpoint(ctx context.Context, _ any, svc *Service) (platform_http.Errorer, error) {
	apps, err := svc.Apps(ctx)
	return appsResponse{Apps: apps, Err: err}, nil
}

type runsRequest struct {
	HostID uint   `query:"host_id,optional"`
	Source string `query:"source,optional"`
	Since  string `query:"since,optional"`
	Limit  int    `query:"limit,optional"`
}

type runsResponse struct {
	Runs []RunView `json:"runs"`
	Err  error     `json:"error,omitempty"`
}

func (r runsResponse) Error() error { return r.Err }

func runsEndpoint(ctx context.Context, request any, svc *Service) (platform_http.Errorer, error) {
	req := request.(*runsRequest)
	runs, err := svc.Runs(ctx, RunsFilter{HostID: req.HostID, Source: req.Source, Since: req.Since, Limit: req.Limit})
	return runsResponse{Runs: runs, Err: err}, nil
}

type configResponse struct {
	*ConfigView
	Err error `json:"error,omitempty"`
}

func (r configResponse) Error() error { return r.Err }

func configEndpoint(ctx context.Context, _ any, svc *Service) (platform_http.Errorer, error) {
	c, err := svc.Config(ctx)
	return configResponse{ConfigView: c, Err: err}, nil
}

type actionsRequest struct {
	ActionRequest
}

type actionsResponse struct {
	*ActionResponse
	Err error `json:"error,omitempty"`
}

func (r actionsResponse) Error() error { return r.Err }

func actionsEndpoint(ctx context.Context, request any, svc *Service) (platform_http.Errorer, error) {
	req := request.(*actionsRequest)
	resp, err := svc.QueueAction(ctx, req.ActionRequest)
	return actionsResponse{ActionResponse: resp, Err: err}, nil
}
