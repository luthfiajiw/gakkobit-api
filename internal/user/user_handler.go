package user

import (
	"errors"
	"log/slog"
	"strings"

	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handler struct {
	pool       *pgxpool.Pool
	adminRepo  AdminRepository
	service    Service
	middleware middleware.Middleware
}

type Summary struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Role        Role      `json:"role"`
}

func NewHandler(pool *pgxpool.Pool, service Service, authMiddleware middleware.Middleware) *Handler {
	var adminRepo AdminRepository
	if pool != nil {
		adminRepo = NewAdminRepository(pool)
	}
	return &Handler{
		pool:       pool,
		adminRepo:  adminRepo,
		service:    service,
		middleware: authMiddleware,
	}
}

func (h *Handler) RegisterRoutes(app *fiber.App) {
	h.registerSocialRoutes(app)
	// Regular user profile endpoints
	userGroup := app.Group("/api/v1/user", h.middleware.AuthMiddleware())
	userGroup.Get("/profile", h.getProfile)
	userGroup.Patch("/profile", h.updateProfile)
	userGroup.Patch("/preferences", h.updatePreferences)
	userGroup.Post("/password", h.changePassword)
	userGroup.Post("/link-google/request-code", h.requestLinkGoogleCode)
	userGroup.Post("/link-google/verify-code", h.verifyLinkGoogleCode)
	userGroup.Post("/link-google", h.linkGoogle)
	userGroup.Post("/unlink-google", h.unlinkGoogle)
	userGroup.Delete("/sessions/other", h.revokeOtherSessions)

	// Admin user endpoints
	adminGroup := app.Group("/api/v1/admin/users", h.middleware.AuthMiddleware(), h.middleware.RequireRole(string(RoleAdmin)))
	adminGroup.Get("", h.list)
	adminGroup.Patch("/:userId/role", h.changeRole)
}

func getUserID(c fiber.Ctx) (uuid.UUID, error) {
	val := c.Locals(utils.UserIDKey)
	id, ok := val.(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, errors.New("pengguna tidak terautentikasi")
	}
	return id, nil
}

func getSessionID(c fiber.Ctx) uuid.UUID {
	val := c.Locals(utils.SessionIDKey)
	id, ok := val.(uuid.UUID)
	if !ok {
		return uuid.Nil
	}
	return id
}

// getProfile godoc
// @Summary Profil pengguna saat ini
// @Description Mengambil data profil diri, status kata sandi, akun Google tertaut, dan daftar sesi aktif.
// @Tags User Profile
// @Produce json
// @Security BearerAuth
// @Success 200 {object} ProfileResponse
// @Failure 401 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /user/profile [get]
func (h *Handler) getProfile(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	sessionID := getSessionID(c)
	data, err := h.service.GetProfile(c.Context(), userID, sessionID)
	if err != nil {
		if errors.Is(err, utils.ErrUserNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengambil data profil"})
	}

	return c.JSON(fiber.Map{"success": true, "data": data})
}

// updateProfile godoc
// @Summary Perbarui profil diri
// @Description Mengubah nama tampilan dan/atau avatar profil.
// @Tags User Profile
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body UpdateProfileRequest true "Data pembaruan profil"
// @Success 200 {object} UpdateProfileResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /user/profile [patch]
func (h *Handler) updateProfile(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	var req UpdateProfileRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "format data tidak valid"})
	}

	updated, err := h.service.UpdateProfile(c.Context(), userID, req)
	if err != nil {
		if errors.Is(err, ErrInvalidProfile) {
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		}
		slog.Error("update profile failed", "user_id", userID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal memperbarui profil"})
	}

	return c.JSON(fiber.Map{"success": true, "data": updated})
}

// updatePreferences godoc
// @Summary Perbarui preferensi belajar pengguna
// @Description Mengubah timezone IANA, batas kata baru SRS harian (5-30), target XP harian (10/20/50/100), dan/atau pengaturan pengingat email harian (aktif/nonaktif, jam 0-23).
// @Tags User Profile
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body UpdatePreferencesRequest true "Data pembaruan preferensi belajar"
// @Success 200 {object} UpdatePreferencesResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /user/preferences [patch]
func (h *Handler) updatePreferences(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	var req UpdatePreferencesRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "format data tidak valid"})
	}

	prefs, err := h.service.UpdatePreferences(c.Context(), userID, req)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidPreferences):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, utils.ErrUserNotFound):
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal memperbarui preferensi belajar"})
		}
	}

	return c.JSON(UpdatePreferencesResponse{Success: true, Data: prefs})
}

// changePassword godoc
// @Summary Ubah atau atur kata sandi
// @Description Memperbarui kata sandi pengguna atau membuat kata sandi pertama kali bagi pengguna OAuth.
// @Tags User Profile
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body ChangePasswordRequest true "Data perubahan kata sandi"
// @Success 200 {object} utils.SuccessRes
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /user/password [post]
func (h *Handler) changePassword(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	var req ChangePasswordRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "format data tidak valid"})
	}

	if err := h.service.ChangePassword(c.Context(), userID, req); err != nil {
		switch {
		case errors.Is(err, ErrWeakPassword),
			errors.Is(err, utils.ErrPasswordNotMatch),
			errors.Is(err, utils.ErrCurrentPasswordRequired),
			errors.Is(err, utils.ErrCurrentPasswordIncorrect):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, utils.ErrUserNotFound):
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			slog.Error("change password failed", "user_id", userID, "error", err)
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal memperbarui kata sandi"})
		}
	}

	return c.JSON(utils.SuccessRes{Success: true, Message: "kata sandi berhasil diperbarui"})
}

// requestLinkGoogleCode godoc
// @Summary Minta kode verifikasi tautan Google
// @Description Mengirimkan kode 6-digit OTP ke email akun untuk verifikasi tautan akun Google.
// @Tags User Profile
// @Produce json
// @Security BearerAuth
// @Success 200 {object} utils.SuccessRes
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 429 {object} utils.ErrorRes
// @Failure 503 {object} utils.ErrorRes
// @Router /user/link-google/request-code [post]
func (h *Handler) requestLinkGoogleCode(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	if err := h.service.RequestLinkGoogleCode(c.Context(), userID); err != nil {
		switch {
		case errors.Is(err, utils.ErrVerificationRateLimited):
			return c.Status(fiber.StatusTooManyRequests).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, utils.ErrMailerDisabled):
			return c.Status(fiber.StatusServiceUnavailable).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, utils.ErrGoogleAlreadyLinked):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			slog.Error("request link google code failed", "user_id", userID, "error", err)
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengirim kode verifikasi"})
		}
	}

	return c.JSON(utils.SuccessRes{Success: true, Message: "kode verifikasi berhasil dikirim ke email Anda"})
}

// verifyLinkGoogleCode godoc
// @Summary Verifikasi kode OTP tautan Google
// @Description Memverifikasi kode 6-digit OTP dan menghasilkan verification_token untuk penautan Google.
// @Tags User Profile
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body VerifyLinkGoogleCodeRequest true "Kode OTP 6-digit"
// @Success 200 {object} VerifyLinkGoogleCodeResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 429 {object} utils.ErrorRes
// @Router /user/link-google/verify-code [post]
func (h *Handler) verifyLinkGoogleCode(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	var req VerifyLinkGoogleCodeRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "format data tidak valid"})
	}

	token, err := h.service.VerifyLinkGoogleCode(c.Context(), userID, req)
	if err != nil {
		switch {
		case errors.Is(err, utils.ErrVerificationAttemptsExceeded):
			return c.Status(fiber.StatusTooManyRequests).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, utils.ErrInvalidVerificationCode):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			slog.Error("verify link google code failed", "user_id", userID, "error", err)
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal memverifikasi kode"})
		}
	}

	return c.JSON(VerifyLinkGoogleCodeResponse{
		Success: true,
		Data: VerifyLinkGoogleCodeData{
			VerificationToken: token,
		},
	})
}

// linkGoogle godoc
// @Summary Hubungkan akun Google
// @Description Menautkan akun Google ke akun pengguna saat ini menggunakan Google ID token dan token verifikasi email.
// @Tags User Profile
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body LinkGoogleRequest true "Google ID Token dan Verification Token"
// @Success 200 {object} utils.SuccessRes
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /user/link-google [post]
func (h *Handler) linkGoogle(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	var req LinkGoogleRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "format data tidak valid"})
	}

	if err := h.service.LinkGoogle(c.Context(), userID, req); err != nil {
		switch {
		case errors.Is(err, utils.ErrGoogleSignInDisabled):
			return c.Status(fiber.StatusServiceUnavailable).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, utils.ErrVerificationRequired),
			errors.Is(err, utils.ErrVerificationTokenInvalid),
			errors.Is(err, utils.ErrInvalidGoogleToken),
			errors.Is(err, utils.ErrGoogleEmailNotVerified),
			errors.Is(err, utils.ErrGoogleAlreadyLinked),
			errors.Is(err, utils.ErrIdentityAlreadyLinked):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			slog.Error("link google failed", "user_id", userID, "error", err)
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal menautkan akun Google"})
		}
	}

	return c.JSON(utils.SuccessRes{Success: true, Message: "akun Google berhasil ditautkan"})
}

// unlinkGoogle godoc
// @Summary Putuskan tautan akun Google
// @Description Memutuskan tautan akun Google dari akun pengguna saat ini menggunakan kata sandi saat ini.
// @Tags User Profile
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body UnlinkGoogleRequest true "Kata sandi saat ini"
// @Success 200 {object} utils.SuccessRes
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /user/unlink-google [post]
func (h *Handler) unlinkGoogle(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	var req UnlinkGoogleRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "format data tidak valid"})
	}

	if err := h.service.UnlinkGoogle(c.Context(), userID, req); err != nil {
		switch {
		case errors.Is(err, utils.ErrUserNotFound):
			return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		case errors.Is(err, utils.ErrCannotUnlinkWithoutPassword),
			errors.Is(err, utils.ErrCurrentPasswordRequired),
			errors.Is(err, utils.ErrCurrentPasswordIncorrect),
			errors.Is(err, utils.ErrGoogleNotLinked):
			return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal memutuskan tautan akun Google"})
		}
	}

	return c.JSON(utils.SuccessRes{Success: true, Message: "tautan akun Google berhasil diputuskan"})
}

// revokeOtherSessions godoc
// @Summary Cabut seluruh sesi lain
// @Description Menutup seluruh sesi masuk aktif pada perangkat lain milik pengguna selain sesi saat ini.
// @Tags User Profile
// @Produce json
// @Security BearerAuth
// @Success 200 {object} utils.SuccessRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /user/sessions/other [delete]
func (h *Handler) revokeOtherSessions(c fiber.Ctx) error {
	userID, err := getUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: err.Error()})
	}

	sessionID := getSessionID(c)
	if err := h.service.RevokeOtherSessions(c.Context(), userID, sessionID); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mencabut sesi lain"})
	}
	h.middleware.InvalidateUser(userID)

	return c.JSON(utils.SuccessRes{Success: true, Message: "seluruh sesi lain berhasil dicabut"})
}

// list godoc
// @Summary Daftar pengguna untuk admin
// @Description Memerlukan role Admin. Mengambil ID, email, nama tampilan, dan role seluruh pengguna berdasarkan created_at dan id.
// @Tags Admin Users
// @Produce json
// @Security BearerAuth
// @Success 200 {object} ListUsersResponse
// @Failure 401 {object} utils.ErrorRes
// @Failure 403 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /admin/users [get]
func (h *Handler) list(c fiber.Ctx) error {
	if h.adminRepo == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(utils.ErrorRes{Success: false, Error: "layanan pengguna tidak tersedia"})
	}
	p := utils.ParsePaginationParams(c)
	roleFilter := strings.TrimSpace(c.Query("role"))

	users, total, err := h.adminRepo.ListUsers(c.Context(), p, roleFilter)
	if err != nil {
		slog.Error("admin list users failed", "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengambil daftar pengguna"})
	}
	meta := utils.BuildPaginationMeta(p, total)
	return c.JSON(ListUsersResponse{Success: true, Data: users, Meta: &meta})
}

// changeRole godoc
// @Summary Ubah role pengguna
// @Description Memerlukan role Admin. Mengubah role menjadi User atau Admin. Role akun sendiri tidak dapat diubah. Perubahan hak akses berlaku pada permintaan berikutnya.
// @Tags Admin Users
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param userId path string true "UUID pengguna" Format(uuid)
// @Param request body ChangeRoleRequest true "Role baru pengguna"
// @Success 200 {object} ChangeRoleResponse
// @Failure 400 {object} utils.ErrorRes
// @Failure 401 {object} utils.ErrorRes
// @Failure 403 {object} utils.ErrorRes
// @Failure 404 {object} utils.ErrorRes
// @Failure 500 {object} utils.ErrorRes
// @Router /admin/users/{userId}/role [patch]
func (h *Handler) changeRole(c fiber.Ctx) error {
	if h.adminRepo == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(utils.ErrorRes{Success: false, Error: "layanan pengguna tidak tersedia"})
	}
	userID, err := utils.ParseUUIDParam(c, "userId")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "ID pengguna tidak valid"})
	}
	var request ChangeRoleRequest
	if err := c.Bind().Body(&request); err != nil || (request.Role != RoleUser && request.Role != RoleAdmin) {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "role harus User atau Admin"})
	}
	if actorID, ok := utils.GetUserID(c); ok && userID == actorID {
		return c.Status(fiber.StatusBadRequest).JSON(utils.ErrorRes{Success: false, Error: "role akun sendiri tidak dapat diubah"})
	}

	u, err := h.adminRepo.ChangeUserRole(c.Context(), userID, request.Role)
	if errors.Is(err, utils.ErrUserNotFound) {
		return c.Status(fiber.StatusNotFound).JSON(utils.ErrorRes{Success: false, Error: "pengguna tidak ditemukan"})
	}
	if err != nil {
		slog.Error("admin change user role failed", "target_user_id", userID, "error", err)
		return c.Status(fiber.StatusInternalServerError).JSON(utils.ErrorRes{Success: false, Error: "gagal mengubah role"})
	}
	h.middleware.InvalidateUser(userID)
	return c.JSON(fiber.Map{"success": true, "data": u})
}
