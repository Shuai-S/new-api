package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	alipaySDK "github.com/smartwalle/alipay/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupSubscriptionDirectTestDB prepares an isolated SQLite database with the
// tables the direct subscription purchase and settle paths touch.
func setupSubscriptionDirectTestDB(t *testing.T) {
	t.Helper()
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.SubscriptionPlan{},
		&model.SubscriptionOrder{},
		&model.UserSubscription{},
		&model.TopUp{},
		&model.Log{},
	))
}

func seedSubscriptionDirectOrder(t *testing.T) model.SubscriptionOrder {
	t.Helper()
	user := &model.User{Id: 502, Username: "directsub", Status: common.UserStatusEnabled, Quota: 1000000}
	require.NoError(t, model.DB.Create(user).Error)
	plan := &model.SubscriptionPlan{
		Id:               1,
		Title:            "Direct Pro",
		PriceAmount:      12.5,
		DurationUnit:     model.SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      1250000,
		QuotaResetPeriod: model.SubscriptionResetDaily,
		Enabled:          true,
	}
	require.NoError(t, model.DB.Create(plan).Error)
	order := model.SubscriptionOrder{
		UserId:          user.Id,
		PlanId:          plan.Id,
		Money:           plan.PriceAmount,
		TradeNo:         "SUBUSR502NODIRECTSUB1",
		PaymentMethod:   model.PaymentMethodAlipayDirect,
		PaymentProvider: model.PaymentProviderAlipayDirect,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, model.DB.Create(&order).Error)
	return order
}

func getSubscriptionDirectOrder(t *testing.T, tradeNo string) model.SubscriptionOrder {
	t.Helper()
	var order model.SubscriptionOrder
	require.NoError(t, model.DB.Where("trade_no = ?", tradeNo).First(&order).Error)
	return order
}

func countUserSubscriptionsDirect(t *testing.T, userId int, planId int) int64 {
	t.Helper()
	var count int64
	require.NoError(t, model.DB.Model(&model.UserSubscription{}).Where("user_id = ? AND plan_id = ?", userId, planId).Count(&count).Error)
	return count
}

func TestSubscriptionDirectPayRejectsDisabledChannel(t *testing.T) {
	setupDirectChannelForTest(t)

	for _, testCase := range []struct {
		path    string
		handler gin.HandlerFunc
	}{
		{"/api/subscription/alipay_direct/pay", SubscriptionRequestAlipayDirectPay},
		{"/api/subscription/wxpay_direct/pay", SubscriptionRequestWxpayDirectPay},
	} {
		router := gin.New()
		router.POST(testCase.path, func(c *gin.Context) {
			c.Set("id", 502)
			testCase.handler(c)
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, testCase.path, strings.NewReader(`{"plan_id":1}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "Payment method does not exist")
	}
}

func TestSubscriptionAlipayDirectWebhookSettlesOrderOnValidCallback(t *testing.T) {
	paymentSetting := setupDirectChannelForTest(t)
	privateKey, privateText, publicText := newDirectRSAKeyPairForTest(t)
	paymentSetting.AlipayDirectEnabled = true
	paymentSetting.AlipayDirectAppId = "2021000123456789"
	paymentSetting.AlipayDirectPrivateKey = privateText
	paymentSetting.AlipayDirectAlipayPublicKey = publicText
	signer := newAlipayDirectTestSigner(privateKey)

	setupSubscriptionDirectTestDB(t)
	order := seedSubscriptionDirectOrder(t)

	values := newAlipayDirectNotificationForTest(t, signer, map[string]string{
		"app_id":       "2021000123456789",
		"out_trade_no": order.TradeNo,
		"trade_no":     "2025120922001400001234",
		"trade_status": string(alipaySDK.TradeStatusSuccess),
		"total_amount": "12.50",
	})
	router := gin.New()
	router.POST("/api/subscription/alipay_direct/webhook", SubscriptionAlipayDirectNotify)
	performCallback := func() string {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/subscription/alipay_direct/webhook", strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		router.ServeHTTP(w, req)
		return w.Body.String()
	}
	assert.Equal(t, "success", performCallback())

	settled := getSubscriptionDirectOrder(t, order.TradeNo)
	assert.Equal(t, common.TopUpStatusSuccess, settled.Status)
	assert.NotZero(t, settled.CompleteTime)

	var topUp model.TopUp
	require.NoError(t, model.DB.Where("trade_no = ?", order.TradeNo).First(&topUp).Error)
	assert.Equal(t, common.TopUpStatusSuccess, topUp.Status)
	assert.InDelta(t, 12.5, topUp.Money, 0.0001)

	var sub model.UserSubscription
	require.NoError(t, model.DB.Where("user_id = ? AND plan_id = ?", order.UserId, order.PlanId).First(&sub).Error)
	assert.Equal(t, "active", sub.Status)
	assert.Equal(t, "order", sub.Source)

	// Replaying the same gateway callback must stay idempotent.
	assert.Equal(t, "success", performCallback())
	assert.Equal(t, int64(1), countUserSubscriptionsDirect(t, order.UserId, order.PlanId))
	assert.Equal(t, common.TopUpStatusSuccess, getSubscriptionDirectOrder(t, order.TradeNo).Status)
}

func TestSubscriptionWxpayDirectWebhookSettlesOrderOnValidCallback(t *testing.T) {
	paymentSetting := setupDirectChannelForTest(t)
	platformKey, privateText, publicText := newDirectRSAKeyPairForTest(t)
	paymentSetting.WxpayDirectEnabled = true
	paymentSetting.WxpayDirectAppId = "wx1234567890"
	paymentSetting.WxpayDirectMchId = "1900000001"
	paymentSetting.WxpayDirectApiV3Key = "0123456789abcdef0123456789abcdef"
	paymentSetting.WxpayDirectCertSerial = "5157F09EFDC096DE15EBE81A470FFA19A3F9CF28"
	paymentSetting.WxpayDirectPrivateKey = privateText
	paymentSetting.WxpayDirectPublicKey = publicText
	paymentSetting.WxpayDirectPublicKeyId = "5157F09EFDC096DE15EBE81A470FFA19A3F9CF28"

	setupSubscriptionDirectTestDB(t)
	order := seedSubscriptionDirectOrder(t)
	require.NoError(t, model.DB.Model(&model.SubscriptionOrder{}).Where("trade_no = ?", order.TradeNo).Updates(map[string]any{
		"payment_method":   model.PaymentMethodWxpayDirect,
		"payment_provider": model.PaymentProviderWxpayDirect,
	}).Error)

	buildCallback := func() *http.Request {
		return newWxpayDirectNotificationForTest(t, platformKey, "5157F09EFDC096DE15EBE81A470FFA19A3F9CF28", "0123456789abcdef0123456789abcdef", map[string]any{
			"out_trade_no":   order.TradeNo,
			"transaction_id": "4210001234202512091234567890",
			"trade_state":    "SUCCESS",
			"amount":         map[string]any{"total": int64(1250), "currency": "CNY"},
		}, "0123456789ab")
	}

	router := gin.New()
	router.POST("/api/wxpay_direct/webhook", SubscriptionWxpayDirectNotify)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, buildCallback())

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "success", w.Body.String())

	settled := getSubscriptionDirectOrder(t, order.TradeNo)
	assert.Equal(t, common.TopUpStatusSuccess, settled.Status)
	var sub model.UserSubscription
	require.NoError(t, model.DB.Where("user_id = ? AND plan_id = ?", order.UserId, order.PlanId).First(&sub).Error)
	assert.Equal(t, "active", sub.Status)

	// Replaying the same gateway callback must stay idempotent.
	replay := httptest.NewRecorder()
	router.ServeHTTP(replay, buildCallback())
	assert.Equal(t, "success", replay.Body.String())
	assert.Equal(t, int64(1), countUserSubscriptionsDirect(t, order.UserId, order.PlanId))
}

func TestGetDirectTopUpStatusFallsBackToSubscriptionOrder(t *testing.T) {
	setupSubscriptionDirectTestDB(t)
	order := seedSubscriptionDirectOrder(t)

	callStatus := func(userId int, tradeNo string) string {
		router := gin.New()
		router.GET("/status", func(c *gin.Context) {
			c.Set("id", userId)
			GetDirectTopUpStatus(c)
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/status?trade_no="+tradeNo, nil)
		router.ServeHTTP(w, req)
		return w.Body.String()
	}

	require.Contains(t, callStatus(order.UserId, order.TradeNo), `"paid":false`)

	require.NoError(t, model.CompleteSubscriptionOrder(order.TradeNo, "manual", model.PaymentProviderAlipayDirect, model.PaymentMethodAlipayDirect))
	body := callStatus(order.UserId, order.TradeNo)
	assert.Contains(t, body, `"paid":true`)
	assert.Contains(t, body, "12.5")

	// Another user must not see the order, and unknown orders fail cleanly.
	assert.Contains(t, callStatus(503, order.TradeNo), `"success":false`)
	assert.Contains(t, callStatus(order.UserId, order.TradeNo+"unknown"), `"success":false`)
}
