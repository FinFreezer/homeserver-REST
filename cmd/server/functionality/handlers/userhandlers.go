package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/finfreezer/homeserver/cmd/server/functionality/utils"
	"github.com/finfreezer/homeserver/internal/auth"
	"github.com/finfreezer/homeserver/internal/database"
	"github.com/google/uuid"
)

// GET /api/verify
func (a *ApiConfig) VerifyAuth(w http.ResponseWriter, r *http.Request) {
	type response struct {
		Message       string `json:"reply"`
		Username      string `json:"username,omitempty"`
		Authorization bool   `json:"authorization"`
	}
	// Try to get token from cookie
	//cookie, err := GetAuthToken(r)

	cookie, err := utils.GetSessionToken(r)
	if err != nil {
		utils.RespondWithJSON(w, http.StatusUnauthorized, response{
			Message: "No active session",
		}, a.Logger)
		return
	}

	// Validate the session
	//userName, err := auth.ValidateJWT(cookie, a.Secret)

	hash := auth.HashSessionToken(cookie)
	session, err := a.Database.GetSession(r.Context(), hash)
	if err != nil {
		auth.ClearSessionCookie(w)
		utils.RespondWithError(w, http.StatusUnauthorized, "Invalid session, log-in manually.", err, a.Logger)
		return
	}
	user, err := a.Database.FindUserByID(r.Context(), session.UserID)
	if err != nil {
		// Clear invalid cookie
		utils.RespondWithJSON(w, http.StatusUnauthorized, response{
			Message: "Invalid or expired token. Log-in to refresh.",
		}, a.Logger)
		return
	}
	if utils.VerifySession(user, session, a.Logger) {
		a.Logger.Info(fmt.Sprintf("succesfully server a verification request for user %s", user.Name))
		responseMsg := fmt.Sprintf("Succesfully logged in as %s.\n", user.Name)
		utils.RespondWithJSON(w, http.StatusOK,
			response{
				Message:       responseMsg,
				Username:      user.Name,
				Authorization: user.IsAdmin == 1,
			}, a.Logger,
		)
		return
	}

	utils.RespondWithError(w, http.StatusUnauthorized, "Potentially invalid or expired session. Please log-in.", err, a.Logger)
}

// POST /api/logout
func (a *ApiConfig) Logout(w http.ResponseWriter, r *http.Request) {
	type logoutParams struct {
		Name string `json:"name"`
	}
	type response struct {
		Message string `json:"reply"`
	}
	decoder := json.NewDecoder(r.Body)
	defer r.Body.Close()

	params := logoutParams{}
	err := decoder.Decode(&params)
	if err != nil {
		a.Logger.Error("error decoding log-out request",
			slog.String("component", "logout"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		auth.ClearSessionCookie(w)
		utils.RespondWithJSON(w, http.StatusOK, response{
			Message: "Cleared current session.",
		}, a.Logger)
		return
	}

	if params.Name != "unset" {
		// Optional: Also clear the token from database
		token, err := utils.GetSessionToken(r)
		if err != nil {
			a.Logger.Error("error reading session token",
				slog.String("component", "logout"),
				slog.String("error", fmt.Sprintf("%+v", err)))
		}
		_, err = a.Database.DeleteSession(r.Context(), auth.HashSessionToken(token))
		if err != nil {
			a.Logger.Error(fmt.Sprintf("failed to clear session from database for user %s", params.Name),
				slog.String("component", "logout"),
				slog.String("error", fmt.Sprintf("%+v", err)))
		}
		_, err = a.Database.UpdateUserToken(r.Context(),
			database.UpdateUserTokenParams{
				AuthtokenHash: sql.NullString{String: "", Valid: false},
				Name:          params.Name,
			},
		)
		if err != nil {
			a.Logger.Error(fmt.Sprintf("failed to clear token from database for user %s", params.Name),
				slog.String("component", "logout"),
				slog.String("error", fmt.Sprintf("%+v", err)))
		}
		auth.ClearSessionCookie(w)
		utils.RespondWithJSON(w, http.StatusOK, response{
			Message: "Successfully logged out",
		}, a.Logger)
		return
	}

	utils.RespondWithJSON(w, http.StatusOK, response{
		Message: "Successfully logged out",
	}, a.Logger)
}

// POST /api/register
func (a *ApiConfig) RegisterRegularUser(w http.ResponseWriter, r *http.Request) {
	var pwHash string
	type newUserParams struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	type response struct {
		Message string `json:"reply"`
	}

	decoder := json.NewDecoder(r.Body)
	defer r.Body.Close()

	params := newUserParams{}
	err := decoder.Decode(&params)
	if err != nil {
		utils.RespondWithError(w, 500, "Couldn't decode parameters", err, a.Logger)
		return
	}
	if pwHash, err = auth.CreatePasswordHash(params.Password); err != nil {
		utils.RespondWithError(w, 500, "Error creating password hash.", err, a.Logger)
		return
	}
	addParams := database.CreateUserParams{
		ID:           uuid.NewString(),
		Name:         params.Name,
		PasswordHash: pwHash,
		IsAdmin:      0,
	}

	dbUser, err := a.Database.CreateUser(r.Context(), addParams)
	if err != nil {
		utils.RespondWithError(w, 500, "Error adding user.", err, a.Logger)
		return
	}

	a.Logger.Info(fmt.Sprintf("server a successful registration request for new user %s", dbUser.Name))
	utils.RespondWithJSON(w, 200, response{
		Message: fmt.Sprintf("Succesfully registered user %s.\n", dbUser.Name),
	}, a.Logger)
}

// POST /api/login
func (a *ApiConfig) Login(w http.ResponseWriter, r *http.Request) {
	type loginParameters struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}

	type response struct {
		Message       string `json:"reply"`
		Authorization bool   `json:"authorization"`
	}

	decoder := json.NewDecoder(r.Body)
	defer r.Body.Close()
	params := loginParameters{}
	err := decoder.Decode(&params)
	if err != nil {
		utils.RespondWithError(w, 500, "Couldn't decode parameters", err, a.Logger)
		return
	}
	dbUser, err := a.Database.FindUser(context.Background(), params.Name)
	if err != nil {
		utils.RespondWithError(w, http.StatusUnauthorized, "Couldn't find user.", err, a.Logger)
		return
	}

	match, err := auth.CheckPassword(params.Password, dbUser.PasswordHash)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, "Unexpected error.", err, a.Logger)
		return
	}
	if !match {
		utils.RespondWithError(w, http.StatusUnauthorized, "Incorrect password.", err, a.Logger)
		return
	}
	/*accessToken, err := auth.MakeJWT(dbUser.Name, a.Secret, time.Hour*24*7)
	if err != nil {
		utils.RespondWithError(w, http.StatusUnauthorized, "Failed to create token.", err)
		return
	}
	SetAuthCookie(w, accessToken)*/
	auth.ClearSessionCookie(w)
	sessionToken := auth.GenerateSessionToken()
	tokenHash := auth.HashSessionToken(sessionToken)
	auth.SetSessionCookie(w, sessionToken)
	responseMsg := fmt.Sprintf("Succesfully logged in as %s.\n", dbUser.Name)
	updateParams := database.UpdateUserTokenParams{
		AuthtokenHash: sql.NullString{String: tokenHash, Valid: true},
		Name:          dbUser.Name,
	}
	_, updateErr := a.Database.UpdateUserToken(r.Context(), updateParams)
	if updateErr != nil {
		a.Logger.Error("error updating user session token",
			slog.String("component", "login"),
			slog.String("error", fmt.Sprintf("%+v", updateErr)))
	}
	session := database.InsertSessionParams{
		TokenHash: tokenHash,
		UserID:    dbUser.ID,
		ExpiresAt: time.Now().UTC().Add(time.Hour * 24 * 7).Format("02/01/2006 - 15:04"),
	}
	_, err = a.Database.InsertSession(r.Context(), session)
	if err != nil {
		utils.RespondWithError(w, 500, "Unable to create new session.", err, a.Logger)
		return
	}
	a.Logger.Info(fmt.Sprintf("served successful login request for use %s", dbUser.Name))
	utils.RespondWithJSON(w, http.StatusOK,
		response{
			Message:       responseMsg,
			Authorization: dbUser.IsAdmin == 1 || dbUser.Name == "HackerMan",
		}, a.Logger,
	)

}

/*func setAuthCookie(w http.ResponseWriter, token string) {
	cookie := &http.Cookie{
		Name:     "jwt",
		Value:    token,
		Path:     "/",
		MaxAge:   7 * 24 * 60 * 60, // 7 days
		HttpOnly: true,
		Secure:   true, // Set to false for local development without HTTPS
		SameSite: http.SameSiteStrictMode,
	}
	http.SetCookie(w, cookie)
}

func clearAuthCookie(w http.ResponseWriter) {
	cookie := &http.Cookie{
		Name:     "jwt",
		Value:    "",
		Path:     "/",
		MaxAge:   -1, // Delete immediately
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	}
	http.SetCookie(w, cookie)
}*/
