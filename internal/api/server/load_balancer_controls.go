package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	apploadbalancer "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	"github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

type memberHealthRequest struct {
	OperatingStatus loadbalancer.OperatingStatus `json:"operating_status"`
}

type listenerStatisticsRequest struct {
	BytesIn           int64 `json:"bytes_in"`
	BytesOut          int64 `json:"bytes_out"`
	ActiveConnections int64 `json:"active_connections"`
	TotalConnections  int64 `json:"total_connections"`
	RequestErrors     int64 `json:"request_errors"`
}

// registerLoadBalancerHealthControls stands in for the reports of amphorae.
func registerLoadBalancerHealthControls(router chi.Router, service *apploadbalancer.Service) {
	router.Put("/load-balancer/members/{resourceID}/operating-status",
		func(w http.ResponseWriter, r *http.Request) {
			var request memberHealthRequest
			if err := readLoadBalancerControl(w, r, &request); err != nil ||
				request.OperatingStatus != loadbalancer.OperatingOnline &&
					request.OperatingStatus != loadbalancer.OperatingError {
				http.Error(w, "The operating_status must be ONLINE or ERROR", http.StatusBadRequest)
				return
			}
			failing := request.OperatingStatus == loadbalancer.OperatingError
			err := service.SetMemberFailing(controlPathParam(r, "resourceID"), failing)
			switch {
			case errors.Is(err, apploadbalancer.ErrMemberNotFound):
				http.Error(w, "Member not found", http.StatusNotFound)
			case errors.Is(err, apploadbalancer.ErrLoadBalancerBusy):
				http.Error(w, "The load balancer of the member is not ACTIVE", http.StatusConflict)
			case errors.Is(err, apploadbalancer.ErrMemberNotMonitored):
				http.Error(w, "No health monitor of an online pool checks the member", http.StatusConflict)
			case err != nil:
				http.Error(w, "Unable to set the operating status", http.StatusInternalServerError)
			default:
				noContent(w, r)
			}
		})
	router.Put("/load-balancer/listeners/{resourceID}/statistics",
		func(w http.ResponseWriter, r *http.Request) {
			var request listenerStatisticsRequest
			if err := readLoadBalancerControl(w, r, &request); err != nil ||
				min(request.BytesIn, request.BytesOut, request.ActiveConnections,
					request.TotalConnections, request.RequestErrors) < 0 {
				http.Error(w, "The counters must be integers of at least 0", http.StatusBadRequest)
				return
			}
			err := service.SetListenerStatistics(
				controlPathParam(r, "resourceID"), loadbalancer.Statistics(request))
			switch {
			case errors.Is(err, apploadbalancer.ErrListenerNotFound):
				http.Error(w, "Listener not found", http.StatusNotFound)
			case err != nil:
				http.Error(w, "Unable to set the statistics", http.StatusInternalServerError)
			default:
				noContent(w, r)
			}
		})
}

func readLoadBalancerControl(w http.ResponseWriter, r *http.Request, request any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(request); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more than one JSON value")
	}
	return nil
}
