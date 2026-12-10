package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	alipaySDK "github.com/smartwalle/alipay/v3"
	wxpayCore "github.com/wechatpay-apiv3/wechatpay-go/core"
	wxpayPayments "github.com/wechatpay-apiv3/wechatpay-go/services/payments"
	wxpayNative "github.com/wechatpay-apiv3/wechatpay-go/services/payments/native"
)

type SubscriptionDirectPayRequest struct {
	PlanId int `json:"plan_id"`
}

// SubscriptionRequestAlipayDirectPay creates a face-to-face Alipay order for
// the given subscription plan and returns the in-site QR code payload, the
// same shape as the wallet direct-pay endpoints.
func SubscriptionRequestAlipayDirectPay(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	if !isAlipayDirectTopUpEnabled() {
		common.ApiErrorT(c, "Payment method does not exist")
		return
	}

	var req SubscriptionDirectPayRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.PlanId <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	plan, err := model.GetSubscriptionPlanById(req.PlanId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !plan.Enabled {
		common.ApiErrorT(c, "Subscription plan is not enabled")
		return
	}
	if plan.PriceAmount < 0.01 {
		common.ApiErrorT(c, "Plan amount is too low")
		return
	}

	userId := c.GetInt("id")
	if plan.MaxPurchasePerUser > 0 {
		count, err := model.CountUserSubscriptionsByPlan(userId, plan.Id)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if count >= int64(plan.MaxPurchasePerUser) {
			common.ApiErrorT(c, "Purchase limit for this plan has been reached")
			return
		}
	}

	client, err := buildAlipayDirectClient()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct subscription pay failed to build client user_id=%d error=%q", userId, err.Error()))
		common.ApiErrorT(c, "Payment information has not been configured by administrator")
		return
	}

	tradeNo := directSubscriptionTradeNo(userId)
	notifyUrl, _ := url.Parse(service.GetCallbackAddress() + "/api/subscription/alipay_direct/webhook")
	param := alipaySDK.TradePreCreate{}
	param.OutTradeNo = tradeNo
	param.TotalAmount = fmt.Sprintf("%.2f", plan.PriceAmount)
	param.Subject = fmt.Sprintf("SUB:%s", plan.Title)
	param.NotifyURL = notifyUrl.String()
	rsp, err := client.TradePreCreate(c.Request.Context(), param)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct subscription pay failed to start user_id=%d trade_no=%s money=%.2f error=%q", userId, tradeNo, plan.PriceAmount, err.Error()))
		common.ApiErrorT(c, "Failed to start payment")
		return
	}
	if rsp == nil || rsp.Error.IsFailure() || rsp.QRCode == "" {
		logDetail := "nil response"
		if rsp != nil {
			logDetail = fmt.Sprintf("code=%s sub_code=%s", rsp.Error.Code, rsp.Error.SubCode)
		}
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct subscription precreate rejected user_id=%d trade_no=%s money=%.2f detail=%s", userId, tradeNo, plan.PriceAmount, logDetail))
		common.ApiErrorT(c, "Failed to start payment")
		return
	}

	order := &model.SubscriptionOrder{
		UserId:          userId,
		PlanId:          plan.Id,
		Money:           plan.PriceAmount,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodAlipayDirect,
		PaymentProvider: model.PaymentProviderAlipayDirect,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := order.Insert(); err != nil {
		common.ApiErrorT(c, "Failed to create order")
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Alipay direct subscription order created user_id=%d plan_id=%d trade_no=%s money=%.2f", userId, plan.Id, tradeNo, plan.PriceAmount))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"qrcode":   rsp.QRCode,
			"trade_no": tradeNo,
			"money":    fmt.Sprintf("%.2f", plan.PriceAmount),
		},
	})
}

// SubscriptionRequestWxpayDirectPay creates a wechatpay Native order for the
// given subscription plan and returns the code URL payload, the same shape
// as the wallet direct-pay endpoints.
func SubscriptionRequestWxpayDirectPay(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}
	if !isWxpayDirectTopUpEnabled() {
		common.ApiErrorT(c, "Payment method does not exist")
		return
	}

	var req SubscriptionDirectPayRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.PlanId <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	plan, err := model.GetSubscriptionPlanById(req.PlanId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !plan.Enabled {
		common.ApiErrorT(c, "Subscription plan is not enabled")
		return
	}
	if plan.PriceAmount < 0.01 {
		common.ApiErrorT(c, "Plan amount is too low")
		return
	}

	userId := c.GetInt("id")
	if plan.MaxPurchasePerUser > 0 {
		count, err := model.CountUserSubscriptionsByPlan(userId, plan.Id)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if count >= int64(plan.MaxPurchasePerUser) {
			common.ApiErrorT(c, "Purchase limit for this plan has been reached")
			return
		}
	}

	client, _, err := buildWxpayDirectClients()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Wxpay direct subscription pay failed to build client user_id=%d error=%q", userId, err.Error()))
		common.ApiErrorT(c, "Payment information has not been configured by administrator")
		return
	}

	tradeNo := directSubscriptionTradeNo(userId)
	notifyUrl, _ := url.Parse(service.GetCallbackAddress() + "/api/subscription/wxpay_direct/webhook")
	serviceApi := wxpayNative.NativeApiService{Client: client}
	rsp, _, err := serviceApi.Prepay(c.Request.Context(), wxpayNative.PrepayRequest{
		Appid:       wxpayCore.String(operation_setting.GetPaymentSetting().WxpayDirectAppId),
		Mchid:       wxpayCore.String(operation_setting.GetPaymentSetting().WxpayDirectMchId),
		Description: wxpayCore.String(fmt.Sprintf("SUB:%s", plan.Title)),
		OutTradeNo:  wxpayCore.String(tradeNo),
		NotifyUrl:   wxpayCore.String(notifyUrl.String()),
		Amount: &wxpayNative.Amount{
			Total:    wxpayCore.Int64(decimal.NewFromFloat(plan.PriceAmount).Shift(2).IntPart()),
			Currency: wxpayCore.String("CNY"),
		},
	})
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Wxpay direct subscription pay failed to start user_id=%d trade_no=%s money=%.2f error=%q", userId, tradeNo, plan.PriceAmount, err.Error()))
		common.ApiErrorT(c, "Failed to start payment")
		return
	}
	if rsp == nil || rsp.CodeUrl == nil || *rsp.CodeUrl == "" {
		logger.LogError(c.Request.Context(), common.LogText("Wxpay direct subscription prepay rejected user_id=%d trade_no=%s money=%.2f detail=nil or empty code_url", userId, tradeNo, plan.PriceAmount))
		common.ApiErrorT(c, "Failed to start payment")
		return
	}

	order := &model.SubscriptionOrder{
		UserId:          userId,
		PlanId:          plan.Id,
		Money:           plan.PriceAmount,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodWxpayDirect,
		PaymentProvider: model.PaymentProviderWxpayDirect,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := order.Insert(); err != nil {
		common.ApiErrorT(c, "Failed to create order")
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Wxpay direct subscription order created user_id=%d plan_id=%d trade_no=%s money=%.2f", userId, plan.Id, tradeNo, plan.PriceAmount))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"qrcode":   *rsp.CodeUrl,
			"trade_no": tradeNo,
			"money":    fmt.Sprintf("%.2f", plan.PriceAmount),
		},
	})
}

// SubscriptionAlipayDirectNotify verifies and settles Alipay direct
// subscription payment notifications. Signature verification uses the
// configured Alipay public key.
func SubscriptionAlipayDirectNotify(c *gin.Context) {
	if !isAlipayDirectWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct subscription webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	if err := c.Request.ParseForm(); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct subscription webhook failed to parse form path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	client, err := buildAlipayDirectClient()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct subscription webhook failed to build client path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	notification, err := client.DecodeNotification(c.Request.Context(), c.Request.Form)
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct subscription webhook signature verification failed path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	payment := operation_setting.GetPaymentSetting()
	if notification.AppId != payment.AlipayDirectAppId {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct subscription webhook app id mismatch path=%q client_ip=%s callback_app_id=%q out_trade_no=%q", c.Request.RequestURI, c.ClientIP(), notification.AppId, notification.OutTradeNo))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Alipay direct subscription webhook received trade_no=%s gateway_trade_no=%s trade_status=%s client_ip=%s", notification.OutTradeNo, notification.TradeNo, notification.TradeStatus, c.ClientIP()))
	if notification.TradeStatus == alipaySDK.TradeStatusSuccess || notification.TradeStatus == alipaySDK.TradeStatusFinished {
		if notification.OutTradeNo == "" {
			logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct subscription webhook missing out_trade_no path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		// 进程内锁只是优化；重复/并发回调的正确性由 CompleteSubscriptionOrder 的
		// 数据库行锁 + 事务内状态校验保证（多实例部署下同样安全）。
		LockOrder(notification.OutTradeNo)
		defer UnlockOrder(notification.OutTradeNo)
		if err := model.CompleteSubscriptionOrder(notification.OutTradeNo, common.GetJsonString(notification), model.PaymentProviderAlipayDirect, model.PaymentMethodAlipayDirect); err != nil {
			logDirectSubscriptionSettleError(c, "Alipay direct subscription settle failed trade_no=%s client_ip=%s error=%q", notification.OutTradeNo, err)
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		logger.LogInfo(c.Request.Context(), common.LogText("Alipay direct subscription settled trade_no=%s client_ip=%s", notification.OutTradeNo, c.ClientIP()))
	}
	_, _ = c.Writer.Write([]byte("success"))
}

// SubscriptionWxpayDirectNotify verifies and settles wechatpay direct
// subscription payment notifications. Verification and decryption use the
// configured merchant public key and API v3 key.
func SubscriptionWxpayDirectNotify(c *gin.Context) {
	if !isWxpayDirectWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Wxpay direct subscription webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	_, notifyHandler, err := buildWxpayDirectClients()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Wxpay direct subscription webhook failed to build client path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	var transaction wxpayPayments.Transaction
	if _, err = notifyHandler.ParseNotifyRequest(c.Request.Context(), c.Request, &transaction); err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Wxpay direct subscription webhook signature verification failed path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	tradeNo := ""
	if transaction.OutTradeNo != nil {
		tradeNo = *transaction.OutTradeNo
	}
	if transaction.TradeState != nil {
		logger.LogInfo(c.Request.Context(), common.LogText("Wxpay direct subscription webhook received trade_no=%s trade_state=%s client_ip=%s", tradeNo, *transaction.TradeState, c.ClientIP()))
	}
	if tradeNo == "" {
		logger.LogWarn(c.Request.Context(), common.LogText("Wxpay direct subscription webhook missing out_trade_no path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	if transaction.TradeState == nil || *transaction.TradeState != "SUCCESS" {
		// Non-success states (CLOSED, REVOKED, PAYERROR) leave the order
		// pending for manual completion or expiry; acknowledge the event.
		logger.LogInfo(c.Request.Context(), common.LogText("Wxpay direct subscription webhook ignored non-success trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("success"))
		return
	}
	gatewayTradeNo := ""
	if transaction.TransactionId != nil {
		gatewayTradeNo = *transaction.TransactionId
	}
	// 进程内锁只是优化；重复/并发回调的正确性由 CompleteSubscriptionOrder 的
	// 数据库行锁 + 事务内状态校验保证（多实例部署下同样安全）。
	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)
	if err := model.CompleteSubscriptionOrder(tradeNo, common.GetJsonString(transaction), model.PaymentProviderWxpayDirect, model.PaymentMethodWxpayDirect); err != nil {
		logDirectSubscriptionSettleError(c, "Wxpay direct subscription settle failed trade_no=%s client_ip=%s error=%q", tradeNo, err)
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Wxpay direct subscription settled trade_no=%s gateway_trade_no=%s client_ip=%s", tradeNo, gatewayTradeNo, c.ClientIP()))
	_, _ = c.Writer.Write([]byte("success"))
}

// directSubscriptionTradeNo builds a SUBUSR-prefixed trade number so
// subscription orders stay distinguishable from wallet direct top-ups.
func directSubscriptionTradeNo(userId int) string {
	return fmt.Sprintf("SUBUSR%dNO%s%d", userId, common.GetRandomString(6), time.Now().Unix())
}

// logDirectSubscriptionSettleError maps CompleteSubscriptionOrder errors to
// log levels matching the wallet direct webhook conventions: unknown orders
// and idempotent/state conflicts warn, everything else errors.
func logDirectSubscriptionSettleError(c *gin.Context, format string, tradeNo string, err error) {
	text := fmt.Sprintf(format, tradeNo, c.ClientIP(), err.Error())
	if errors.Is(err, model.ErrSubscriptionOrderNotFound) || errors.Is(err, model.ErrPaymentMethodMismatch) || errors.Is(err, model.ErrSubscriptionOrderStatusInvalid) {
		logger.LogWarn(c.Request.Context(), common.LogText("%s", text))
		return
	}
	logger.LogError(c.Request.Context(), common.LogText("%s", text))
}
