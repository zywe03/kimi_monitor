package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/AyakuraYuki/balancescope/internal/model"
	"github.com/AyakuraYuki/balancescope/internal/secrets"
)

func positiveID(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": name + " 必须是正整数"})
		return 0, false
	}
	return id, true
}

func validAccountName(c *gin.Context, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 128 || strings.ContainsRune(name, 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "账号名称不能为空，最多 128 个字符且不能含空字符"})
		return false
	}
	return true
}

func (app *console) addAccount(c *gin.Context) {
	var form struct {
		Platform model.Platform `json:"platform"`
		Name     string         `json:"name"`
		Remark   string         `json:"remark"`
	}
	if !decodeJSON(c, &form) || !validRemark(c, form.Remark) || !validAccountName(c, form.Name) {
		return
	}
	platform, err := model.ParsePlatform(string(form.Platform))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	account, err := app.db.CreateAccount(c.Request.Context(), platform, form.Name, form.Remark, time.Now())
	if err != nil {
		storeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"id":       account.ID,
		"platform": account.Platform,
		"name":     account.Name,
	})
}

func (app *console) updateAccount(c *gin.Context) {
	id, ok := positiveID(c, "id")
	if !ok {
		return
	}
	var form struct {
		Name   *string `json:"name"`
		Remark *string `json:"remark"`
	}
	if !decodeJSON(c, &form) {
		return
	}
	if form.Name == nil || form.Remark == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供账号名称和备注"})
		return
	}
	if !validAccountName(c, *form.Name) || !validRemark(c, *form.Remark) {
		return
	}
	if err := app.db.UpdateAccount(c.Request.Context(), id, *form.Name, *form.Remark); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (app *console) changeAccountMonitoring(c *gin.Context) {
	id, ok := positiveID(c, "id")
	if !ok {
		return
	}
	var form struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeJSON(c, &form) {
		return
	}
	if form.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供 enabled 布尔值"})
		return
	}
	if err := app.db.SetAccountMonitoring(c.Request.Context(), id, *form.Enabled); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (app *console) archiveAccount(c *gin.Context) {
	id, ok := positiveID(c, "id")
	if !ok {
		return
	}
	if err := app.db.ArchiveAccount(c.Request.Context(), id, time.Now()); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (app *console) mergeAccount(c *gin.Context) {
	sourceID, ok := positiveID(c, "id")
	if !ok {
		return
	}
	var form struct {
		TargetAccountID *int64 `json:"target_account_id"`
	}
	if !decodeJSON(c, &form) {
		return
	}
	if form.TargetAccountID == nil || *form.TargetAccountID < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供有效的 target_account_id"})
		return
	}
	if err := app.db.MergeAccounts(c.Request.Context(), sourceID, *form.TargetAccountID, time.Now()); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (app *console) addKey(c *gin.Context) {
	accountID, ok := positiveID(c, "id")
	if !ok {
		return
	}
	var form struct {
		Key    string `json:"api_key"`
		Remark string `json:"remark"`
	}
	if !decodeJSON(c, &form) || !validRemark(c, form.Remark) {
		return
	}
	key := strings.TrimSpace(form.Key)
	if key == "" || len(key) > 4096 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "API Key 不能为空且长度不能超过 4096 字节"})
		return
	}
	account, err := app.db.GetAccount(c.Request.Context(), accountID)
	if err != nil {
		storeError(c, err)
		return
	}
	var name string
	if account.Platform == model.PlatformKimi {
		name, err = secrets.MaskToken(key)
	} else {
		name, err = secrets.MaskAPIKey(key)
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ciphertext, err := app.cipher.Encrypt(key)
	if err != nil {
		storeError(c, err)
		return
	}
	token, err := app.db.AddKey(c.Request.Context(), accountID, name, form.Remark, app.cipher.Digest(key), ciphertext, time.Now())
	if err != nil {
		storeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"id":         token.ID,
		"account_id": accountID,
		"name":       token.Name,
	})
}

func (app *console) changeKeyRemark(c *gin.Context) {
	id, ok := positiveID(c, "id")
	if !ok {
		return
	}
	var form struct {
		Remark *string `json:"remark"`
	}
	if !decodeJSON(c, &form) {
		return
	}
	if form.Remark == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供备注，空字符串可清除备注"})
		return
	}
	if !validRemark(c, *form.Remark) {
		return
	}
	if _, err := app.db.SetTokenRemark(c.Request.Context(), strconv.FormatInt(id, 10), *form.Remark); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (app *console) changeKeyMonitoring(c *gin.Context) {
	id, ok := positiveID(c, "id")
	if !ok {
		return
	}
	var form struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeJSON(c, &form) {
		return
	}
	if form.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供 enabled 布尔值"})
		return
	}
	if _, err := app.db.SetTokenMonitoring(c.Request.Context(), strconv.FormatInt(id, 10), *form.Enabled); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (app *console) moveKey(c *gin.Context) {
	id, ok := positiveID(c, "id")
	if !ok {
		return
	}
	var form struct {
		TargetAccountID *int64 `json:"target_account_id"`
	}
	if !decodeJSON(c, &form) {
		return
	}
	if form.TargetAccountID == nil || *form.TargetAccountID < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供有效的 target_account_id"})
		return
	}
	if err := app.db.MoveToken(c.Request.Context(), id, *form.TargetAccountID); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (app *console) archiveKey(c *gin.Context) {
	id, ok := positiveID(c, "id")
	if !ok {
		return
	}
	if _, err := app.db.RemoveToken(c.Request.Context(), strconv.FormatInt(id, 10)); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
