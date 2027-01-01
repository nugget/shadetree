// Package api serves Shadetree's authenticated archive, public site identity,
// API reference and local health probe. Guest reads require explicit opt-in.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/auth"
	"github.com/nugget/shadetree/internal/passkey"
	"github.com/nugget/shadetree/internal/preview"
	"github.com/nugget/shadetree/internal/requestlog"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

type server struct {
	db       *pgxpool.Pool
	log      *slog.Logger
	access   *auth.Middleware
	guests   bool
	web      *webAuth
	previews *preview.Client
	// started is when the handler was built, just before the server
	// listens. It carries a monotonic reading for the reported uptime.
	started time.Time
}

type fleetResponse struct {
	Vehicles []vehicle.Summary `json:"vehicles"`
}

type errorResponse struct {
	Error  string `json:"error"`
	Detail string `json:"detail,omitempty"`
}

// New returns a concurrent handler for the v1 API and GET /healthz. Supply
// the application pool checked by [store.CheckAccess] and a non-nil logger.
// Matched requests get a fresh X-Request-ID that identifies their log events.
// The caller owns the pool and sets the default socket deadlines. Requests
// have five seconds for database work. Authenticated media transfers have
// five minutes for the file and a separate five seconds to fetch it or
// recheck access and save it.
// Every enabled account with a token can read the archive, download originals
// and edit its own preferences and profile picture. Members and administrators
// can create or edit archive records, upload originals and read which build
// is running and since when. Only administrators can list uploads, withdraw
// records and manage accounts, other users’ pictures, site settings and
// artwork. Issuing enrollment links requires [NewWithSite] and an origin.
// Site names, the accent color, public images and the API reference require
// no token. Workshop contact details require authentication.
// The probe accepts only loopback peers
// and returns 204 if the pool can reach PostgreSQL or 503 if it cannot.
func New(db *pgxpool.Pool, logger *slog.Logger) http.Handler {
	return NewWithSite(db, logger, nil)
}

// NewWithSite serves the same API as [New] and enables browser
// authentication and the workshop UI for site. A nil site leaves
// bearer-only access intact without registering the browser pages.
// Each server owns its pending challenges. Use one process per installation.
func NewWithSite(db *pgxpool.Pool, logger *slog.Logger, site *passkey.Site) http.Handler {
	return NewWithPreviews(db, logger, site, nil, false)
}

// NewWithPreviews serves [NewWithSite] with an optional private renderer.
// With a nil client, visible originals return 204 on both preview routes.
// Each preview has 20 seconds for work including the queue and renderer.
// Set guests only after verifying [store.GuestAuthorized] at startup.
// Guest reads require current database consent even after startup.
func NewWithPreviews(db *pgxpool.Pool, logger *slog.Logger, site *passkey.Site, previews *preview.Client, guests bool) http.Handler {
	s := server{db: db, guests: guests, log: logger, previews: previews, started: time.Now()}
	var origin string
	if site != nil {
		origin = site.Origin()
		s.web = newWebAuth(site)
	}
	s.access = auth.New(db, origin, databaseTimeout, s.deny, guests)
	return s.routes().dispatch
}

// Keep the ServeMux private so page and reference handlers register through
// the same pattern inventory as the authenticated API.
type routeMux struct {
	dispatch *http.ServeMux
	patterns []string
	wrap     func(http.Handler) http.Handler
}

func (m *routeMux) Handle(pattern string, handler http.Handler) {
	m.dispatch.Handle(pattern, m.wrap(handler))
	m.patterns = append(m.patterns, pattern)
}

func (m *routeMux) HandleFunc(pattern string, handler http.HandlerFunc) {
	m.Handle(pattern, handler)
}

func (s server) routes() *routeMux {
	mux := &routeMux{dispatch: http.NewServeMux(), wrap: s.serveRoute}
	mux.HandleFunc("GET /healthz", s.health)
	s.reference(mux)
	for pattern, handle := range s.publicRoutes() {
		mux.Handle(pattern, s.public(handle))
	}
	for pattern, route := range s.archiveRoutes() {
		mux.Handle(pattern, s.protect(auth.Archive, route.minimum, route.handle))
	}
	if s.web != nil {
		for path, handler := range s.browserRoutes() {
			mux.HandleFunc("GET "+path, handler)
		}
		for pattern, route := range s.webRoutes() {
			mux.Handle(pattern, s.protect(route.mode, route.minimum, route.handle))
		}
	}
	return mux
}

type archiveHandler func(http.ResponseWriter, *http.Request, store.Actor)

type archiveRoute struct {
	minimum store.Role
	handle  archiveHandler
}

// Keep the patterns enumerable so tests can compare both directions with OpenAPI.
func (s server) archiveRoutes() map[string]archiveRoute {
	sets, wheels, tires, mountings := store.WheelSets(), store.Wheels(), store.Tires(), store.Mountings()
	services, workshops, metrics := store.Services(), store.Workshops(), store.Metrics()
	return map[string]archiveRoute{
		"GET /api/v1/about":                               {store.Member, s.about},
		"GET /api/v1/admin/users":                         {store.Admin, s.users},
		"POST /api/v1/admin/users":                        {store.Admin, createRecord(s, store.CreateUser)},
		"GET /api/v1/admin/users/{id}":                    {store.Admin, readRecord(s, store.User)},
		"PUT /api/v1/admin/users/{id}":                    {store.Admin, editRecord(s, store.ReplaceUser)},
		"DELETE /api/v1/admin/users/{id}":                 {store.Admin, recordAction(s, "disable_user", store.DisableUser)},
		"POST /api/v1/admin/users/{id}/enable":            {store.Admin, recordAction(s, "enable_user", store.EnableUser)},
		"POST /api/v1/admin/users/{id}/invite":            {store.Admin, s.inviteUser},
		"DELETE /api/v1/admin/users/{id}/links/{link_id}": {store.Admin, s.cancelUserLink},

		"GET /api/v1/site/settings":          {store.Viewer, s.settings},
		"PATCH /api/v1/site/settings":        {store.Admin, s.editSettings},
		siteUploadPattern:                    {store.Admin, s.editAsset},
		"DELETE /api/v1/site/assets/{asset}": {store.Admin, s.editAsset},

		"GET /api/v1/users/{id}/picture":    {store.Viewer, s.picture},
		pictureUploadPattern:                {store.Viewer, s.editPicture},
		"DELETE /api/v1/users/{id}/picture": {store.Viewer, s.editPicture},

		"GET /api/v1/me":               {store.Viewer, s.me},
		"GET /api/v1/me/preferences":   {store.Viewer, s.preferences},
		"PATCH /api/v1/me/preferences": {store.Viewer, s.updatePreferences},

		"GET /api/v1/vehicles":      {store.Guest, s.vehicles},
		"POST /api/v1/vehicles":     {store.Member, createRecord(s, store.CreateVehicle)},
		"GET /api/v1/vehicles/{id}": {store.Guest, readRecord(s, store.VehicleProfile)},
		"PUT /api/v1/vehicles/{id}": {store.Member, editRecord(s, store.ReplaceVehicle)},

		"GET /api/v1/vehicles/{id}/overview": {store.Guest, s.overview},
		"GET /api/v1/vehicles/{id}/activity": {store.Guest, s.activity},

		"GET /api/v1/vehicles/{id}/odometer-readings": {store.Guest, listHistory(s, store.ReadingHistory, readingPage)},
		"POST /api/v1/odometer-readings":              {store.Member, createRecord(s, store.CreateReading)},
		"GET /api/v1/odometer-readings/{id}":          {store.Guest, readRecord(s, store.OdometerReading)},
		"PUT /api/v1/odometer-readings/{id}":          {store.Member, editRecord(s, store.ReplaceReading)},
		"DELETE /api/v1/odometer-readings/{id}":       {store.Admin, withdrawRecord(s, store.WithdrawReading)},
		"PATCH /api/v1/odometer-readings/{id}":        {store.Member, editRecord(s, store.ReassignReading)},

		"GET /api/v1/vehicles/{id}/fuel-fills":          {store.Guest, listHistory(s, store.FillHistory, fillPage)},
		"GET /api/v1/fuel-fills/{id}/media-attachments": {store.Guest, listHistory(s, store.FillAttachments, attachmentPage)},
		"POST /api/v1/fuel-fills":                       {store.Member, createRecord(s, store.CreateFill)},
		"GET /api/v1/fuel-fills/{id}":                   {store.Guest, readRecord(s, store.FuelFill)},
		"PUT /api/v1/fuel-fills/{id}":                   {store.Member, editRecord(s, store.ReplaceFill)},
		"DELETE /api/v1/fuel-fills/{id}":                {store.Admin, s.withdrawFill},
		"PATCH /api/v1/fuel-fills/{id}":                 {store.Member, editRecord(s, store.ReassignFill)},

		"GET /api/v1/vehicles/{id}/events":          {store.Guest, listHistory(s, store.EventHistory, eventPage)},
		"GET /api/v1/events":                        {store.Guest, s.events},
		"POST /api/v1/events":                       {store.Member, createRecord(s, store.CreateEvent)},
		"GET /api/v1/events/{id}":                   {store.Guest, readRecord(s, store.Event)},
		"PUT /api/v1/events/{id}":                   {store.Member, editRecord(s, store.ReplaceEvent)},
		"GET /api/v1/events/{id}/media-attachments": {store.Guest, listHistory(s, store.EventAttachments, attachmentPage)},
		"DELETE /api/v1/events/{id}":                {store.Admin, withdrawRecord(s, store.WithdrawEvent)},
		"GET /api/v1/events/{id}/odometer-readings": {store.Guest, listHistory(s, store.EventReadings, readingPage)},
		"GET /api/v1/events/{id}/fuel-fills":        {store.Guest, listHistory(s, store.EventFills, fillPage)},

		"GET /api/v1/vehicles/{id}/expenses":        {store.Guest, listHistory(s, store.ExpenseHistory, expensePage)},
		"POST /api/v1/expenses":                     {store.Member, createRecord(s, store.CreateExpense)},
		"GET /api/v1/expenses/{id}":                 {store.Guest, readRecord(s, store.Expense)},
		"PUT /api/v1/expenses/{id}":                 {store.Member, editRecord(s, store.ReplaceExpense)},
		"PATCH /api/v1/expenses/{id}":               {store.Member, editRecord(s, store.ReassignExpense)},
		"DELETE /api/v1/expenses/{id}":              {store.Admin, withdrawRecord(s, store.WithdrawExpense)},
		"GET /api/v1/vehicles/{id}/logbook-entries": {store.Guest, listHistory(s, store.LogbookHistory, logbookPage)},
		"POST /api/v1/logbook-entries":              {store.Member, createRecord(s, store.CreateLogbookEntry)},
		"GET /api/v1/logbook-entries/{id}":          {store.Guest, readRecord(s, store.LogbookEntry)},
		"PUT /api/v1/logbook-entries/{id}":          {store.Member, editRecord(s, store.ReplaceLogbookEntry)},
		"PATCH /api/v1/logbook-entries/{id}":        {store.Member, editRecord(s, store.ReassignLogbookEntry)},
		"DELETE /api/v1/logbook-entries/{id}":       {store.Admin, withdrawRecord(s, store.WithdrawLogbookEntry)},

		"GET /api/v1/registration-renewals":       {store.Guest, s.registrationRenewals},
		"GET /api/v1/vehicles/{id}/registrations": {store.Guest, s.registrations},
		"POST /api/v1/registrations":              {store.Member, createRecord(s, store.CreateRegistration)},
		"GET /api/v1/registrations/{id}":          {store.Guest, readRecord(s, store.Registration)},
		"PUT /api/v1/registrations/{id}":          {store.Member, editRecord(s, store.ReplaceRegistration)},
		"PATCH /api/v1/registrations/{id}":        {store.Member, editRecord(s, store.ReassignRegistration)},
		"DELETE /api/v1/registrations/{id}":       {store.Admin, withdrawRecord(s, store.WithdrawRegistration)},

		"GET /api/v1/services":         {store.Guest, listRecords(s, store.ServiceDirectory, serviceList)},
		"POST /api/v1/services":        {store.Member, createRecord(s, services.Create)},
		"GET /api/v1/services/{id}":    {store.Guest, readRecord(s, services.Get)},
		"PUT /api/v1/services/{id}":    {store.Member, editRecord(s, services.Replace)},
		"DELETE /api/v1/services/{id}": {store.Admin, withdrawRecord(s, services.Retire)},

		"GET /api/v1/workshops":         {store.Guest, listRecords(s, workshops.List, directory)},
		"POST /api/v1/workshops":        {store.Member, createRecord(s, workshops.Create)},
		"GET /api/v1/workshops/{id}":    {store.Guest, readRecord(s, workshops.Get)},
		"PUT /api/v1/workshops/{id}":    {store.Member, editRecord(s, workshops.Replace)},
		"DELETE /api/v1/workshops/{id}": {store.Admin, withdrawRecord(s, workshops.Retire)},
		"GET /api/v1/technicians":       {store.Guest, listRecords(s, store.Technicians, directory)},

		"GET /api/v1/service-reminders":               {store.Guest, s.serviceReminders},
		"GET /api/v1/vehicles/{id}/service-schedules": {store.Guest, listHistory(s, store.ScheduleHistory, schedulePage)},
		"POST /api/v1/service-schedules":              {store.Member, createRecord(s, store.CreateSchedule)},
		"GET /api/v1/service-schedules/{id}":          {store.Guest, readRecord(s, store.Schedule)},
		"PUT /api/v1/service-schedules/{id}":          {store.Member, editRecord(s, store.ReplaceSchedule)},
		"DELETE /api/v1/service-schedules/{id}":       {store.Admin, withdrawRecord(s, store.WithdrawSchedule)},

		"GET /api/v1/vehicles/{id}/work-records":    {store.Guest, listHistory(s, store.WorkHistory, visitPage)},
		"GET /api/v1/vehicles/{id}/work-costs":      {store.Guest, listHistory(s, store.WorkCosts, workCostPage)},
		"GET /api/v1/vehicles/{id}/service-credits": {store.Guest, s.serviceCredits},
		"POST /api/v1/work-records":                 {store.Member, createRecord(s, store.CreateWorkRecord)},
		"GET /api/v1/work-records/{id}":             {store.Guest, readRecord(s, store.WorkRecord)},
		"PUT /api/v1/work-records/{id}":             {store.Member, editRecord(s, store.ReplaceWorkRecord)},
		"PATCH /api/v1/work-records/{id}":           {store.Member, editRecord(s, store.ReassignWorkRecord)},
		"DELETE /api/v1/work-records/{id}":          {store.Admin, withdrawRecord(s, store.WithdrawWorkRecord)},

		"GET /api/v1/vehicles/{id}/open-work-records":      {store.Guest, listHistory(s, store.OpenWork, visitPage)},
		"GET /api/v1/work-records/{id}/journal":            {store.Guest, listHistory(s, store.WorkJournal, journalPage)},
		"POST /api/v1/work-records/{id}/odometer-readings": {store.Member, s.addWorkReading},
		"POST /api/v1/work-updates":                        {store.Member, createRecord(s, store.CreateWorkUpdate)},
		"GET /api/v1/work-updates/{id}":                    {store.Guest, readRecord(s, store.WorkUpdate)},
		"PUT /api/v1/work-updates/{id}":                    {store.Member, editRecord(s, store.ReplaceWorkUpdate)},
		"DELETE /api/v1/work-updates/{id}":                 {store.Admin, withdrawRecord(s, store.WithdrawWorkUpdate)},

		"GET /api/v1/work-records/{id}/media-attachments": {store.Guest, listHistory(s, store.WorkAttachments, attachmentPage)},
		"GET /api/v1/work-records/{id}/measurement-sets":  {store.Guest, listHistory(s, store.WorkMeasurements, measurementPage)},
		"GET /api/v1/work-records/{id}/squawks":           {store.Guest, listHistory(s, store.WorkSquawks, squawkPage)},
		"GET /api/v1/work-records/{id}/wheel-changes":     {store.Guest, listHistory(s, store.WorkWheelChanges, wheelChangePage)},
		"GET /api/v1/work-records/{id}/tire-mountings":    {store.Guest, listHistory(s, store.WorkMountings, mountingPage)},

		"GET /api/v1/squawks":               {store.Guest, listRecords(s, store.SquawkQueue, queue)},
		"GET /api/v1/vehicles/{id}/squawks": {store.Guest, listHistory(s, store.SquawkHistory, squawkPage)},
		"POST /api/v1/squawks":              {store.Member, createRecord(s, store.CreateSquawk)},
		"GET /api/v1/squawks/{id}":          {store.Guest, readRecord(s, store.Squawk)},
		"PUT /api/v1/squawks/{id}":          {store.Member, editRecord(s, store.ReplaceSquawk)},
		"PATCH /api/v1/squawks/{id}":        {store.Member, editRecord(s, store.UpdateSquawk)},
		"DELETE /api/v1/squawks/{id}":       {store.Admin, withdrawRecord(s, store.WithdrawSquawk)},

		"GET /api/v1/wheel-sets":         {store.Guest, listRecords(s, sets.List, wheelSetList)},
		"POST /api/v1/wheel-sets":        {store.Member, createRecord(s, sets.Create)},
		"GET /api/v1/wheel-sets/{id}":    {store.Guest, readRecord(s, sets.Get)},
		"PUT /api/v1/wheel-sets/{id}":    {store.Member, editRecord(s, sets.Replace)},
		"DELETE /api/v1/wheel-sets/{id}": {store.Admin, withdrawRecord(s, sets.Withdraw)},

		"GET /api/v1/wheels":         {store.Guest, listRecords(s, wheels.List, wheelList)},
		"POST /api/v1/wheels":        {store.Member, createRecord(s, wheels.Create)},
		"GET /api/v1/wheels/{id}":    {store.Guest, readRecord(s, wheels.Get)},
		"PUT /api/v1/wheels/{id}":    {store.Member, editRecord(s, wheels.Replace)},
		"DELETE /api/v1/wheels/{id}": {store.Admin, withdrawRecord(s, wheels.Withdraw)},

		"GET /api/v1/tires":         {store.Guest, listRecords(s, tires.List, tireList)},
		"POST /api/v1/tires":        {store.Member, createRecord(s, tires.Create)},
		"GET /api/v1/tires/{id}":    {store.Guest, readRecord(s, tires.Get)},
		"PUT /api/v1/tires/{id}":    {store.Member, editRecord(s, tires.Replace)},
		"DELETE /api/v1/tires/{id}": {store.Admin, withdrawRecord(s, tires.Withdraw)},

		"GET /api/v1/tire-mountings":         {store.Guest, listRecords(s, mountings.List, mountingList)},
		"POST /api/v1/tire-mountings":        {store.Member, createRecord(s, mountings.Create)},
		"GET /api/v1/tire-mountings/{id}":    {store.Guest, readRecord(s, mountings.Get)},
		"PUT /api/v1/tire-mountings/{id}":    {store.Member, editRecord(s, mountings.Replace)},
		"DELETE /api/v1/tire-mountings/{id}": {store.Admin, withdrawRecord(s, mountings.Withdraw)},

		"GET /api/v1/vehicles/{id}/wheel-equipment":     {store.Guest, readRecord(s, store.VehicleEquipment)},
		"POST /api/v1/vehicles/{id}/wheel-equipment":    {store.Member, s.changeEquipment},
		"GET /api/v1/vehicles/{id}/wheel-changes":       {store.Guest, listHistory(s, store.WheelHistory, wheelChangePage)},
		"POST /api/v1/wheel-changes":                    {store.Member, createRecord(s, store.CreateWheelChange)},
		"GET /api/v1/wheel-changes/{id}":                {store.Guest, readRecord(s, store.WheelChange)},
		"PUT /api/v1/wheel-changes/{id}":                {store.Member, editRecord(s, store.ReplaceWheelChange)},
		"DELETE /api/v1/wheel-changes/{id}":             {store.Admin, withdrawRecord(s, store.WithdrawWheelChange)},
		"GET /api/v1/vehicles/{id}/wheel-installations": {store.Guest, listHistory(s, store.InstallationHistory, installationPage)},
		"GET /api/v1/tire-mileage":                      {store.Guest, listRecords(s, store.TireMileage, mileageList)},
		"GET /api/v1/tires/{id}/measurement-sets":       {store.Guest, listHistory(s, store.TireMeasurements, measurementPage)},
		"GET /api/v1/tires/{id}/media-attachments":      {store.Guest, listHistory(s, store.TireAttachments, attachmentPage)},

		"GET /api/v1/metrics":         {store.Guest, listRecords(s, store.MetricDirectory, metricList)},
		"POST /api/v1/metrics":        {store.Member, createRecord(s, metrics.Create)},
		"GET /api/v1/metrics/{id}":    {store.Guest, readRecord(s, metrics.Get)},
		"PUT /api/v1/metrics/{id}":    {store.Member, editRecord(s, metrics.Replace)},
		"DELETE /api/v1/metrics/{id}": {store.Admin, withdrawRecord(s, metrics.Retire)},

		"GET /api/v1/vehicles/{id}/def-reports":                      {store.Guest, listHistory(s, store.DEFHistory, defPage)},
		"GET /api/v1/vehicles/{id}/measurement-sets":                 {store.Guest, listHistory(s, store.MeasurementHistory, measurementPage)},
		"POST /api/v1/measurement-sets":                              {store.Member, createRecord(s, store.CreateMeasurementSet)},
		"GET /api/v1/measurement-sets/{id}":                          {store.Guest, readRecord(s, store.MeasurementSet)},
		replaceSetPattern:                                            {store.Member, editRecord(s, store.ReplaceMeasurementSet)},
		"PATCH /api/v1/measurement-sets/{id}":                        {store.Member, editRecord(s, store.ReassignMeasurementSet)},
		"DELETE /api/v1/measurement-sets/{id}":                       {store.Admin, withdrawRecord(s, store.WithdrawMeasurementSet)},
		"DELETE /api/v1/measurement-sets/{id}/readings/{reading_id}": {store.Admin, s.withdrawMeasurement},

		"GET /api/v1/media":         {store.Admin, s.uploads},
		uploadPattern:               {uploadRole, s.upload},
		"GET /api/v1/media/{id}":    {store.Guest, s.readMedia},
		"PUT /api/v1/media/{id}":    {store.Member, editRecord(s, store.ReplaceMetadata)},
		"DELETE /api/v1/media/{id}": {store.Admin, withdrawRecord(s, store.WithdrawMedia)},
		downloadPattern:             {store.Guest, s.download},
		thumbnailPattern:            {store.Guest, s.preview},
		previewPattern:              {store.Guest, s.preview},

		"GET /api/v1/vehicles/{id}/media-attachments": {store.Guest, listHistory(s, store.AttachmentHistory, attachmentPage)},
		"POST /api/v1/media-attachments":              {store.Member, createRecord(s, store.CreateAttachment)},
		"GET /api/v1/media-attachments/{id}":          {store.Guest, readRecord(s, store.Attachment)},
		"PUT /api/v1/media-attachments/{id}":          {store.Member, editRecord(s, store.ReplaceAttachment)},
		"DELETE /api/v1/media-attachments/{id}":       {store.Admin, withdrawRecord(s, store.WithdrawAttachment)},
	}
}

func (s server) health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !peer.Addr().IsLoopback() {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const databaseTimeout = 5 * time.Second

func (h archiveHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h(w, r, auth.Current(r).Actor)
}

type browserOnlyKey struct{}

func (s server) protect(mode auth.Mode, minimum store.Role, h http.Handler) http.Handler {
	next := s.access.Require(mode, minimum, h)
	if mode == auth.Archive {
		return apiHandler(next)
	}
	// Both middleware and handlers can reject credentials. Select the
	// challenge from the route, regardless of what the client sent.
	return apiHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), browserOnlyKey{}, true)))
	}))
}

func apiHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func apiHandler(next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		apiHeaders(w)
		// Transfers have independent socket and database budgets.
		switch r.Pattern {
		case uploadPattern, downloadPattern, thumbnailPattern, previewPattern, siteUploadPattern, pictureUploadPattern:
		default:
			ctx, cancel := requestlog.WithTimeout(r.Context(), databaseTimeout)
			defer cancel()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	}
}

func (s server) deny(w http.ResponseWriter, r *http.Request, err error) {
	s.denyAccess(w, r, "authenticate", err)
}

func (s server) denyAccess(w http.ResponseWriter, r *http.Request, operation string, err error) {
	switch {
	case errors.Is(err, store.ErrUnauthorized):
		s.unauthorized(w, r)
	case errors.Is(err, auth.ErrForbidden):
		s.fail(r.Context(), w, http.StatusForbidden)
	default:
		s.databaseError(w, r, operation, err)
	}
}

func (s server) unauthorized(w http.ResponseWriter, r *http.Request) {
	challenge := `Bearer realm="shadetree"`
	if r.Context().Value(browserOnlyKey{}) == true {
		challenge = `ShadetreeBrowser realm="shadetree"`
	}
	w.Header().Set("WWW-Authenticate", challenge)
	s.fail(r.Context(), w, http.StatusUnauthorized)
}

func (s server) vehicles(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	status := "active"
	if r.URL.RawQuery != "" {
		query, err := url.ParseQuery(r.URL.RawQuery)
		status = query.Get("status")
		if err != nil || len(query) != 1 || len(query["status"]) != 1 ||
			(status != "active" && status != "retired" && status != "all") {
			s.fail(r.Context(), w, http.StatusBadRequest)
			return
		}
	}
	list, err := store.Fleet(r.Context(), s.db, status)
	if err != nil {
		s.databaseError(w, r, "list", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, fleetResponse{list})
}

func (s server) fail(ctx context.Context, w http.ResponseWriter, status int) {
	s.write(ctx, w, status, errorResponse{Error: http.StatusText(status)})
}

func (s server) write(ctx context.Context, w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil && !errors.Is(ctx.Err(), context.Canceled) {
		s.requestLogger(ctx).ErrorContext(ctx, "write response failed", "status", status)
	}
}
