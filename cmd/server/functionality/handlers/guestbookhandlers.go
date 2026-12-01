package handlers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/finfreezer/homeserver/cmd/server/functionality/utils"
	"github.com/finfreezer/homeserver/internal/database"
	"github.com/google/uuid"
)

// POST /dev/wipeEntries
func (a *ApiConfig) WipeGuestbook(w http.ResponseWriter, r *http.Request) {
	type request struct {
		IsAuthorized bool `json:"hasPrivilege"`
	}
	type response struct {
		Message string `json:"reply"`
	}
	decoder := json.NewDecoder(r.Body)
	defer r.Body.Close()

	params := request{}
	err := decoder.Decode(&params)
	if err != nil {
		utils.RespondWithError(w, 500, "Error decoding request.", err, a.Logger)
		return
	}
	if !params.IsAuthorized {
		utils.RespondWithError(w, 403, "Please log-in to an authorized user to complete this action.", err, a.Logger)
		return
	}
	err = a.Database.DeleteGuestbookEntries(r.Context())
	if err != nil {
		utils.RespondWithError(w, 500, "Error wiping guestbook entries.", err, a.Logger)
		return
	}
	a.Logger.Info("served successfull request to wipe guestbook")
	utils.RespondWithJSON(w, 200, response{
		Message: "Guestbook cleared successfully.",
	}, a.Logger)
}

// POST /dev/deleteEntry
func (a *ApiConfig) DeleteGuestbookEntry(w http.ResponseWriter, r *http.Request) {
	type deleteParams struct {
		EntryId string `json:"id"`
	}
	type response struct {
		Message string `json:"reply"`
	}
	decoder := json.NewDecoder(r.Body)
	defer r.Body.Close()

	params := deleteParams{}
	err := decoder.Decode(&params)
	if err != nil {
		utils.RespondWithError(w, 500, "Couldn't create guestbook database entry.", err, a.Logger)
		return
	}
	deleteId, err := uuid.Parse(params.EntryId)
	if err != nil {
		utils.RespondWithError(w, 500, "Faulty message ID.", err, a.Logger)
		return
	}
	foundMessage, err := a.Database.DeleteSpecificGuestbookEntry(r.Context(), deleteId.String())
	if err != nil {
		utils.RespondWithError(w, 500, "Faulty message ID.", err, a.Logger)
		return
	}
	a.Logger.Info(fmt.Sprintf("succesfully served a request to delete guestbook entry with id %s", params.EntryId))
	utils.RespondWithJSON(w, 200, response{
		Message: fmt.Sprintf("Deleted message with ID %s succesfully.\n", foundMessage.ID),
	}, a.Logger)
}

// GET /api/getEntries
func (a *ApiConfig) GetGuestbookEntries(w http.ResponseWriter, r *http.Request) {
	type GuestbookBackend struct {
		ID        string `json:"ID"`
		CreatedAt string `json:"CreatedAt"`
		UpdatedAt string `json:"UpdatedAt"`
		Author    string `json:"Author"`
		Content   string `json:"Content"`
	}
	type response struct {
		Entries []GuestbookBackend `json:"messages"`
		Message string             `json:"reply"`
	}

	EntriesData, err := a.Database.GetGuestbookEntries(r.Context())
	ResponseEntries := []GuestbookBackend{}
	if err != nil {
		utils.RespondWithError(w, 500, "Error getting entries.", err, a.Logger)
		return
	}
	for _, entry := range EntriesData {
		createdTime, err := time.Parse("2006-01-02 15:04:05", entry.CreatedAt)
		if err != nil {
			utils.RespondWithError(w, 500, "Unexpected or faulty timestamp in database.", err, a.Logger)
			return
		}
		updatedTime, err := time.Parse("2006-01-02 15:04:05", entry.UpdatedAt)
		if err != nil {
			utils.RespondWithError(w, 500, "Unexpected or faulty timestamp in database.", err, a.Logger)
			return
		}
		ResponseEntries = append(ResponseEntries, GuestbookBackend{
			ID:        entry.ID,
			CreatedAt: createdTime.Format("02/01/2006 - 15:04"),
			UpdatedAt: updatedTime.Format("02/01/2006 - 15:04"),
			Author:    entry.Author,
			Content:   entry.Content,
		})
	}
	a.Logger.Info("succesfully served a request to get guestbook data")
	utils.RespondWithJSON(w, 200, response{
		Entries: ResponseEntries,
		Message: "Data successfully fetched.",
	}, a.Logger)
}

// POST /api/addEntry
func (a *ApiConfig) AddGuestbookEntry(w http.ResponseWriter, r *http.Request) {
	type guestbookParams struct {
		EntryId string `json:"id"`
		Author  string `json:"author"`
		Message string `json:"content"`
	}
	type response struct {
		Message string `json:"reply"`
	}
	decoder := json.NewDecoder(r.Body)
	defer r.Body.Close()

	params := guestbookParams{}
	err := decoder.Decode(&params)
	if err != nil {
		utils.RespondWithError(w, 500, "Couldn't create guestbook database entry.", err, a.Logger)
		return
	}
	EntryIdValue, err := uuid.Parse(params.EntryId)
	if err != nil {
		utils.RespondWithError(w, 500, "Unable to parse message ID", err, a.Logger)
		return
	}
	if params.Message == "" {
		params.Message = "I'm a big dummy."
	}
	var Authorid uuid.NullUUID
	user, err := a.Database.FindUser(r.Context(), params.Author)
	if err == nil {
		Authorid = uuid.NullUUID{UUID: uuid.MustParse(user.ID), Valid: true}
	} else {
		Authorid = uuid.NullUUID{Valid: false}
	}
	databaseParams := database.CreateGuestbookEntryParams{
		ID:       EntryIdValue.String(),
		Author:   params.Author,
		Content:  params.Message,
		Authorid: sql.NullString{String: Authorid.UUID.String(), Valid: true},
	}
	_, err = a.Database.CreateGuestbookEntry(r.Context(), databaseParams)
	if err != nil {
		utils.RespondWithError(w, 500, "Error creating new guestbook entry to database.", err, a.Logger)
		return
	}
	a.Logger.Info(fmt.Sprintf("succesfully served a request to create a new guestbook entry for ID %s", params.EntryId))
	utils.RespondWithJSON(w, 200, response{
		Message: "Guestbook entry added successfully.",
	}, a.Logger)
}
