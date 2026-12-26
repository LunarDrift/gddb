package main

import (
	"database/sql"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LunarDrift/deadabase/internal"
	"github.com/LunarDrift/deadabase/internal/database"
)

// dateFilters holds the optional values for the handleSearchShowsFromDate endpoint
type dateFilters struct {
	year  int32
	month int32
	day   int32
}

// handlerShows parses the query parameter and chooses the appropriate endpoint
func (s *server) handleShowsFromQueryParam(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	switch {
	case query.Has("year") ||
		query.Has("month") ||
		query.Has("day") ||
		query.Has("weekday") ||
		query.Has("location") ||
		query.Has("city") ||
		query.Has("song") ||
		query.Has("venue") ||
		query.Has("notes") ||
		query.Has("set_name") ||
		query.Has("has_notes"):
		s.handleSearchShows(w, r)

	case query.Has("start_date") || query.Has("end_date"):
		s.handleGetShowsBetweenDates(w, r)

	default:
		s.handleGetAllShows(w, r)
	}
}

func (s *server) handleGetShowFromDate(w http.ResponseWriter, r *http.Request) {
	dateInput := r.PathValue("date")
	if dateInput == "" {
		respondWithError(w, http.StatusBadRequest, errBadRequest, nil)
		return
	}
	date, err := time.Parse(time.DateOnly, dateInput)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Invalid date format. Want YYYY-MM-DD", err)
		return
	}
	showRows, err := s.queries.GetShowDetailsFromDate(r.Context(), date)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	type response struct {
		Count   int   `json:"count"`
		Results []any `json:"results"`
	}

	// If no shows for this date: don't 404, just return empty array
	// Let the consumer deal with how it's shown to the user
	if len(showRows) == 0 {
		respondWithJSON(w, http.StatusOK, response{
			Count:   0,
			Results: []any{},
		})
		return
	}

	// some dates have multiple shows attached - early show + late show
	// need to sort those separately so they don't get combined into a single show object
	groups := [][]internal.ShowSortInput{}
	for _, row := range showRows {
		parsed := internal.RowToShowSortInput(row)
		if n := len(groups); n > 0 && groups[n-1][0].ShowID == parsed.ShowID {
			groups[n-1] = append(groups[n-1], parsed)
		} else {
			groups = append(groups, []internal.ShowSortInput{parsed})
		}
	}

	results := []any{}
	for _, group := range groups {
		resp, err := s.buildShowResponse(r, group)
		if err != nil {
			respondWithError(w, http.StatusInternalServerError, errInternal, err)
			return
		}
		results = append(results, resp)
	}

	respondWithJSON(w, http.StatusOK, response{
		Count:   len(results),
		Results: results,
	})
}

func (s *server) handleGetShowFromID(w http.ResponseWriter, r *http.Request) {
	showID := r.PathValue("showID")
	if showID == "" {
		respondWithError(w, http.StatusBadRequest, errBadRequest, nil)
		return
	}
	id, err := strconv.Atoi(showID)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, errBadRequest, err)
		return
	}

	showRows, err := s.queries.GetShowDetailsFromID(r.Context(), int32(id))
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	if len(showRows) == 0 {
		respondWithError(w, http.StatusNotFound, errShowsNotFound, nil)
		return
	}

	parsedShow := []internal.ShowSortInput{}
	for _, row := range showRows {
		parsedShow = append(parsedShow, internal.RowToShowSortInput(row))
	}

	resp, err := s.buildShowResponse(r, parsedShow)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	respondWithJSON(w, http.StatusOK, resp)
}

func (s *server) handleGetRandomShow(w http.ResponseWriter, r *http.Request) {
	allIDs, err := s.queries.GetAllShowIDs(r.Context())
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}
	if len(allIDs) == 0 {
		respondWithError(w, http.StatusInternalServerError, errInternal, nil)
		return
	}
	id := allIDs[rand.Intn(len(allIDs))]

	showRows, err := s.queries.GetShowDetailsFromID(r.Context(), int32(id))
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	if len(showRows) == 0 {
		respondWithError(w, http.StatusInternalServerError, errInternal, nil)
		return
	}

	parsedShow := []internal.ShowSortInput{}
	for _, row := range showRows {
		parsedShow = append(parsedShow, internal.RowToShowSortInput(row))
	}

	resp, err := s.buildShowResponse(r, parsedShow)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	respondWithJSON(w, http.StatusOK, resp)
}

func (s *server) handleGetShowsBetweenDates(w http.ResponseWriter, r *http.Request) {
	startDateStr := r.URL.Query().Get("start_date")
	endDateStr := r.URL.Query().Get("end_date")
	if startDateStr == "" || endDateStr == "" {
		respondWithError(w, http.StatusBadRequest, "Missing a date parameter. Must provide both 'start_date' and 'end_date'", nil)
		return
	}

	limit, offset, err := parsePagination(r)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, err.Error(), err)
		return
	}

	startDate, err := time.Parse(time.DateOnly, startDateStr)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Invalid 'start_date' format, expected YYYY-MM-DD", err)
		return
	}
	endDate, err := time.Parse(time.DateOnly, endDateStr)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Invalid 'end_date' format, expected YYYY-MM-DD", err)
		return
	}

	if endDate.Before(startDate) {
		respondWithError(w, http.StatusBadRequest, "'end_date' must be later than 'start_date'", nil)
		return
	}

	showRows, err := s.queries.GetShowsBetweenDates(r.Context(), database.GetShowsBetweenDatesParams{
		StartDate:  startDate,
		EndDate:    endDate,
		PageOffset: int32(offset),
		PageLimit:  int32(limit),
	})
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	if len(showRows) == 0 {
		if offset > 0 {
			respondWithError(w, http.StatusBadRequest, errOffsetOutOfRange, nil)
			return
		}

		// Don't respond with 404 if there weren't any shows found. Return
		// an empty array and let the caller deal with how it's shown to the user
		respondWithJSON(w, http.StatusOK, internal.Paginated[internal.ShowMeta]{
			Count:    0,
			Next:     nil,
			Previous: nil,
			Results:  []internal.ShowMeta{},
		})
		return
	}

	next, prev := buildLinks(r, int(showRows[0].Count), offset, limit)
	showResults := internal.Paginated[internal.ShowMeta]{
		Count:    showRows[0].Count,
		Next:     next,
		Previous: prev,
		Results:  make([]internal.ShowMeta, 0, len(showRows)),
	}
	for _, row := range showRows {
		showResults.Results = append(showResults.Results, internal.RowToShowMeta(row))
	}
	respondWithJSON(w, http.StatusOK, showResults)
}

// TODO: empty response should not 404. Just return an empty array and let
// the consumer deal with how it is shown to the user
func (s *server) handleGetShowsFromTodaysDate(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePagination(r)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, err.Error(), err)
		return
	}

	showRows, err := s.queries.GetShowsFromTodaysDate(r.Context(), database.GetShowsFromTodaysDateParams{
		PageOffset: int32(offset),
		PageLimit:  int32(limit),
	})
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	if len(showRows) == 0 && offset > 0 {
		respondWithError(w, http.StatusBadRequest, errOffsetOutOfRange, nil)
		return
	}
	if len(showRows) == 0 && offset == 0 {
		respondWithError(w, http.StatusNotFound, errShowsNotFound, nil)
		return
	}

	next, prev := buildLinks(r, int(showRows[0].Count), offset, limit)

	results := internal.Paginated[internal.ShowMeta]{
		Count:    showRows[0].Count,
		Next:     next,
		Previous: prev,
		Results:  make([]internal.ShowMeta, 0, len(showRows)),
	}
	for _, row := range showRows {
		results.Results = append(results.Results, internal.RowToShowMeta(row))
	}
	respondWithJSON(w, http.StatusOK, results)
}

func (s *server) handleGetAcousticShows(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePagination(r)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, err.Error(), err)
		return
	}

	showRows, err := s.queries.GetAcousticShows(r.Context(), database.GetAcousticShowsParams{
		PageOffset: int32(offset),
		PageLimit:  int32(limit),
	})
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	if len(showRows) == 0 && offset > 0 {
		respondWithError(w, http.StatusBadRequest, errOffsetOutOfRange, nil)
		return
	}
	if len(showRows) == 0 && offset == 0 {
		respondWithError(w, http.StatusInternalServerError, errInternal, nil)
	}

	next, prev := buildLinks(r, int(showRows[0].Count), offset, limit)
	results := internal.Paginated[internal.ShowMeta]{
		Count:    showRows[0].Count,
		Next:     next,
		Previous: prev,
		Results:  make([]internal.ShowMeta, 0, len(showRows)),
	}
	for _, row := range showRows {
		results.Results = append(results.Results, internal.RowToShowMeta(row))
	}

	respondWithJSON(w, http.StatusOK, results)
}

func (s *server) handleGetShowsWithSongDebuts(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePagination(r)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, err.Error(), err)
		return
	}

	showRows, err := s.queries.GetSongDebuts(r.Context(), database.GetSongDebutsParams{
		PageOffset: int32(offset),
		PageLimit:  int32(limit),
	})
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}
	if len(showRows) == 0 && offset > 0 {
		respondWithError(w, http.StatusBadRequest, errOffsetOutOfRange, nil)
		return
	}
	if len(showRows) == 0 && offset == 0 {
		respondWithError(w, http.StatusInternalServerError, errInternal, nil)
		return
	}

	next, prev := buildLinks(r, int(showRows[0].Count), offset, limit)
	results := internal.Paginated[internal.ShowMeta]{
		Count:    showRows[0].Count,
		Next:     next,
		Previous: prev,
		Results:  make([]internal.ShowMeta, 0, len(showRows)),
	}
	for _, row := range showRows {
		results.Results = append(results.Results, internal.RowToShowMeta(row))
	}

	respondWithJSON(w, http.StatusOK, results)
}

func (s *server) handleGetAllShows(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePagination(r)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, err.Error(), err)
		return
	}

	showRows, err := s.queries.GetAllShows(r.Context(), database.GetAllShowsParams{
		PageOffset: int32(offset),
		PageLimit:  int32(limit),
	})
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	if len(showRows) == 0 && offset > 0 {
		respondWithError(w, http.StatusBadRequest, errOffsetOutOfRange, nil)
		return
	}
	if len(showRows) == 0 && offset == 0 {
		respondWithError(w, http.StatusInternalServerError, errInternal, nil)
		return
	}

	next, prev := buildLinks(r, int(showRows[0].Count), offset, limit)
	results := internal.Paginated[internal.ShowMeta]{
		Count:    showRows[0].Count,
		Next:     next,
		Previous: prev,
		Results:  make([]internal.ShowMeta, 0, len(showRows)),
	}
	for _, row := range showRows {
		results.Results = append(results.Results, internal.RowToShowMeta(row))
	}

	respondWithJSON(w, http.StatusOK, results)
}

// TODO: empty response should not 404. Just return an empty array and let
// the consumer deal with how it is shown to the user
func (s *server) handleSearchShows(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	filters := internal.ShowSearchFilters{
		Year:     query.Get("year"),
		Month:    query.Get("month"),
		Day:      query.Get("day"),
		Weekday:  query.Get("weekday"),
		Location: query.Get("location"),
		City:     query.Get("city"),
		Song:     query.Get("song"),
		Venue:    query.Get("venue"),
		Notes:    query.Get("notes"),
		SetName:  query.Get("set_name"),
		HasNotes: query.Get("has_notes"),
	}

	dateParts, err := validateDateParts(filters.Year, filters.Month, filters.Day)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, errBadRequest, err)
		return
	}

	weekday := strings.TrimSpace(strings.ToLower(filters.Weekday))
	if !isValidDayOfWeek(weekday) {
		respondWithError(w, http.StatusBadRequest, errBadRequest, nil)
		return
	}

	location := strings.TrimSpace(strings.ToLower(filters.Location))
	ok, err := s.isValidLocation(r.Context(), location)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}
	if !ok {
		respondWithError(w, http.StatusBadRequest, errBadRequest, nil)
		return
	}

	setName := strings.TrimSpace(strings.ToLower(filters.SetName))
	if validSetName := isValidSetName(setName); !validSetName {
		respondWithError(w, http.StatusBadRequest, errBadRequest, err)
		return
	}

	hasNotes, err := strToNullBool(filters.HasNotes)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, errBadRequest, err)
		return
	}

	limit, offset, err := parsePagination(r)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, err.Error(), err)
		return
	}

	showRows, err := s.queries.SearchShowsWithFilters(r.Context(), database.SearchShowsWithFiltersParams{
		PageOffset: int32(offset),
		PageLimit:  int32(limit),
		Year:       sql.NullInt32{Int32: dateParts.year, Valid: filters.Year != ""},
		Month:      sql.NullInt32{Int32: dateParts.month, Valid: filters.Month != ""},
		Day:        sql.NullInt32{Int32: dateParts.day, Valid: filters.Day != ""},
		Weekday:    sql.NullString{String: filters.Weekday, Valid: filters.Weekday != ""},
		Location:   sql.NullString{String: location, Valid: filters.Location != ""},
		City:       sql.NullString{String: fuzzyPattern(filters.City), Valid: filters.City != ""},
		Song:       sql.NullString{String: fuzzyPattern(filters.Song), Valid: filters.Song != ""},
		Venue:      sql.NullString{String: fuzzyPattern(filters.Venue), Valid: filters.Venue != ""},
		Notes:      sql.NullString{String: fuzzyPattern(filters.Notes), Valid: filters.Notes != ""},
		SetName:    sql.NullString{String: setName, Valid: filters.SetName != ""},
		HasNotes:   hasNotes,
	})
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}

	if len(showRows) == 0 && offset > 0 {
		respondWithError(w, http.StatusBadRequest, errOffsetOutOfRange, nil)
		return
	}
	if len(showRows) == 0 && offset == 0 {
		respondWithError(w, http.StatusNotFound, errShowsSearchNotFound, err)
		return
	}

	next, prev := buildLinks(r, int(showRows[0].Count), offset, limit)
	results := internal.Paginated[internal.ShowMeta]{
		Count:    showRows[0].Count,
		Next:     next,
		Previous: prev,
		Results:  make([]internal.ShowMeta, 0, len(showRows)),
	}
	for _, row := range showRows {
		results.Results = append(results.Results, internal.RowToShowMeta(row))
	}

	respondWithJSON(w, http.StatusOK, results)
}

func (s *server) handleGetVenueStats(w http.ResponseWriter, r *http.Request) {
	venueStatRows, err := s.queries.ListVenueStats(r.Context())
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, errInternal, err)
		return
	}
	results := []internal.ListVenueStatsRow{}
	for _, row := range venueStatRows {
		results = append(results, internal.ListVenueStatsRow{
			City:        row.City,
			Location:    row.Location,
			Venue:       row.Venue,
			ShowsPlayed: row.ShowsPlayed,
		})
	}
	respondWithJSON(w, http.StatusOK, results)
}
