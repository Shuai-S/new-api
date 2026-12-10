package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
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
	wxpayVerifier "github.com/wechatpay-apiv3/wechatpay-go/core/auth/verifiers"
	wxpayNotify "github.com/wechatpay-apiv3/wechatpay-go/core/notify"
	wxpayOption "github.com/wechatpay-apiv3/wechatpay-go/core/option"
	wxpayPayments "github.com/wechatpay-apiv3/wechatpay-go/services/payments"
	wxpayNative "github.com/wechatpay-apiv3/wechatpay-go/services/payments/native"
	"gorm.io/gorm"
)

// wxpayDirectEventTransactionSuccess is the wechatpay event type for a
// completed payment notification.
const wxpayDirectEventTransactionSuccess = "TRANSACTION.SUCCESS"

// The direct-pay clients are rebuilt from the current settings on every use.
// Key parsing is cheap, and rebuilding makes settings changes effective
// immediately without a restart.
func buildAlipayDirectClient() (*alipaySDK.Client, error) {
	payment := operation_setting.GetPaymentSetting()
	if strings.TrimSpace(payment.AlipayDirectAppId) == "" || strings.TrimSpace(payment.AlipayDirectPrivateKey) == "" {
		return nil, errors.New("alipay direct payment is not configured")
	}
	client, err := alipaySDK.New(payment.AlipayDirectAppId, payment.AlipayDirectPrivateKey, true)
	if err != nil {
		return nil, err
	}
	if err = client.LoadAliPayPublicKey(payment.AlipayDirectAlipayPublicKey); err != nil {
		return nil, err
	}
	return client, nil
}

// buildWxpayDirectClients returns the wechatpay core client and the notify
// handler for the merchant public-key verification mode.
func buildWxpayDirectClients() (*wxpayCore.Client, *wxpayNotify.Handler, error) {
	payment := operation_setting.GetPaymentSetting()
	privateKey, err := operation_setting.ParseWxpayDirectPrivateKey(payment.WxpayDirectPrivateKey)
	if err != nil {
		return nil, nil, err
	}
	publicKey, err := operation_setting.ParseWxpayDirectPublicKey(payment.WxpayDirectPublicKey)
	if err != nil {
		return nil, nil, err
	}
	verifier := wxpayVerifier.NewSHA256WithRSAPubkeyVerifier(payment.WxpayDirectPublicKeyId, *publicKey)
	client, err := wxpayCore.NewClient(
		context.Background(),
		wxpayOption.WithMerchantCredential(payment.WxpayDirectMchId, payment.WxpayDirectCertSerial, privateKey),
		wxpayOption.WithVerifier(verifier),
	)
	if err != nil {
		return nil, nil, err
	}
	notifyHandler, err := wxpayNotify.NewRSANotifyHandler(payment.WxpayDirectApiV3Key, verifier)
	if err != nil {
		return nil, nil, err
	}
	return client, notifyHandler, nil
}

// getDirectMinTopup raises the global minimum top-up for a direct channel
// when the channel carries its own stricter minimum.
func getDirectMinTopup(channelMinTopUp int) int64 {
	minTopup := getMinTopup()
	if int64(channelMinTopUp) > minTopup {
		return int64(channelMinTopUp)
	}
	return minTopup
}

// directTradeNo generates the merchant order number for a direct top-up, in
// the same USR<user>NO<random><unix> shape as the Epay gateway orders.
func directTradeNo(userId int) string {
	tradeNo := fmt.Sprintf("USR%dNO%s", userId, fmt.Sprintf("%s%d", common.GetRandomString(6), time.Now().Unix()))
	return tradeNo
}

// insertDirectTopUp stores the pending order created for a direct payment.
func insertDirectTopUp(c *gin.Context, userId int, amount int64, payMoney float64, tradeNo string, paymentMethod string, provider string) error {
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dAmount := decimal.NewFromInt(amount)
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		amount = dAmount.Div(dQuotaPerUnit).IntPart()
	}
	topUp := &model.TopUp{
		UserId:          userId,
		Amount:          amount,
		Money:           payMoney,
		TradeNo:         tradeNo,
		PaymentMethod:   paymentMethod,
		PaymentProvider: provider,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("%s failed to create top-up order user_id=%d trade_no=%s amount=%d error=%q", provider, userId, tradeNo, amount, err.Error()))
		return err
	}
	return nil
}

// RequestAlipayDirectPay creates an Alipay face-to-face (当面付) order and
// returns the QR code payload for the in-console payment dialog.
func RequestAlipayDirectPay(c *gin.Context) {
	if !isAlipayDirectTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment method does not exist"))
		return
	}
	var req AmountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	minTopup := getDirectMinTopup(operation_setting.GetPaymentSetting().AlipayDirectMinTopUp)
	if req.Amount < minTopup {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minTopup}))
		return
	}
	id := c.GetInt("id")
	if rejectInvalidTopUpQuota(c, id, req.Amount) {
		return
	}
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	payMoney := getPayMoney(req.Amount, group)
	if payMoney < 0.01 {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	client, err := buildAlipayDirectClient()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct failed to build client user_id=%d error=%q", id, err.Error()))
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	tradeNo := directTradeNo(id)
	notifyUrl, _ := url.Parse(service.GetCallbackAddress() + "/api/alipay_direct/webhook")
	param := alipaySDK.TradePreCreate{}
	param.OutTradeNo = tradeNo
	param.TotalAmount = strconv.FormatFloat(payMoney, 'f', 2, 64)
	param.Subject = fmt.Sprintf("TUC%d", req.Amount)
	param.NotifyURL = notifyUrl.String()
	rsp, err := client.TradePreCreate(c.Request.Context(), param)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct failed to start payment user_id=%d trade_no=%s amount=%d error=%q", id, tradeNo, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	if rsp == nil || rsp.Error.IsFailure() || rsp.QRCode == "" {
		logDetail := "nil response"
		if rsp != nil {
			logDetail = fmt.Sprintf("code=%s sub_code=%s", rsp.Error.Code, rsp.Error.SubCode)
		}
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct precreate rejected user_id=%d trade_no=%s amount=%d detail=%s", id, tradeNo, req.Amount, logDetail))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	if err = insertDirectTopUp(c, id, req.Amount, payMoney, tradeNo, model.PaymentMethodAlipayDirect, model.PaymentProviderAlipayDirect); err != nil {
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Alipay direct order created user_id=%d trade_no=%s amount=%d money=%.2f", id, tradeNo, req.Amount, payMoney))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"qrcode":   rsp.QRCode,
			"trade_no": tradeNo,
			"money":    strconv.FormatFloat(payMoney, 'f', 2, 64),
		},
	})
}

// AlipayDirectNotify verifies and settles Alipay direct payment
// notifications. Signature verification uses the configured Alipay public
// key, so the response reflects verification and settlement results.
func AlipayDirectNotify(c *gin.Context) {
	if !isAlipayDirectWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	if err := c.Request.ParseForm(); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct webhook failed to parse form path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	client, err := buildAlipayDirectClient()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Alipay direct webhook failed to build client path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	notification, err := client.DecodeNotification(c.Request.Context(), c.Request.Form)
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct webhook signature verification failed path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	payment := operation_setting.GetPaymentSetting()
	if notification.AppId != payment.AlipayDirectAppId {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct webhook app id mismatch path=%q client_ip=%s callback_app_id=%q out_trade_no=%q", c.Request.RequestURI, c.ClientIP(), notification.AppId, notification.OutTradeNo))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Alipay direct webhook received trade_no=%s gateway_trade_no=%s trade_status=%s client_ip=%s", notification.OutTradeNo, notification.TradeNo, notification.TradeStatus, c.ClientIP()))
	if notification.TradeStatus == alipaySDK.TradeStatusSuccess || notification.TradeStatus == alipaySDK.TradeStatusFinished {
		if notification.OutTradeNo == "" {
			logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct webhook missing out_trade_no path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		// 进程内锁只是优化；重复/并发回调的正确性由 RechargeDirect 的
		// 数据库行锁 + 事务内状态校验保证（多实例部署下同样安全）。
		LockOrder(notification.OutTradeNo)
		defer UnlockOrder(notification.OutTradeNo)
		alreadyDone, err := model.RechargeDirect(notification.OutTradeNo, model.PaymentProviderAlipayDirect, notification.TradeNo, c.ClientIP())
		if err != nil {
			switch {
			case errors.Is(err, model.ErrTopUpNotFound):
				logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct callback order not found trade_no=%s gateway_trade_no=%s client_ip=%s", notification.OutTradeNo, notification.TradeNo, c.ClientIP()))
			case errors.Is(err, model.ErrPaymentMethodMismatch):
				logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct order payment gateway mismatch trade_no=%s client_ip=%s", notification.OutTradeNo, c.ClientIP()))
			case errors.Is(err, model.ErrTopUpStatusInvalid):
				logger.LogWarn(c.Request.Context(), common.LogText("Alipay direct order status invalid trade_no=%s client_ip=%s", notification.OutTradeNo, c.ClientIP()))
			default:
				logger.LogError(c.Request.Context(), common.LogText("Alipay direct top-up processing failed trade_no=%s client_ip=%s error=%q", notification.OutTradeNo, c.ClientIP(), err.Error()))
			}
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		if alreadyDone {
			logger.LogInfo(c.Request.Context(), common.LogText("Alipay direct duplicate callback ignored trade_no=%s client_ip=%s", notification.OutTradeNo, c.ClientIP()))
		} else {
			logger.LogInfo(c.Request.Context(), common.LogText("Alipay direct top-up succeeded trade_no=%s client_ip=%s", notification.OutTradeNo, c.ClientIP()))
		}
	}
	_, _ = c.Writer.Write([]byte("success"))
}

// RequestWxpayDirectPay creates a wechatpay Native (scan-to-pay) order and
// returns the code_url payload for the in-console payment dialog.
func RequestWxpayDirectPay(c *gin.Context) {
	if !isWxpayDirectTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment method does not exist"))
		return
	}
	var req AmountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	minTopup := getDirectMinTopup(operation_setting.GetPaymentSetting().WxpayDirectMinTopUp)
	if req.Amount < minTopup {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minTopup}))
		return
	}
	id := c.GetInt("id")
	if rejectInvalidTopUpQuota(c, id, req.Amount) {
		return
	}
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	payMoney := getPayMoney(req.Amount, group)
	if payMoney < 0.01 {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	client, _, err := buildWxpayDirectClients()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Wxpay direct failed to build client user_id=%d error=%q", id, err.Error()))
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	tradeNo := directTradeNo(id)
	notifyUrl, _ := url.Parse(service.GetCallbackAddress() + "/api/wxpay_direct/webhook")
	serviceApi := wxpayNative.NativeApiService{Client: client}
	rsp, _, err := serviceApi.Prepay(c.Request.Context(), wxpayNative.PrepayRequest{
		Appid:       wxpayCore.String(operation_setting.GetPaymentSetting().WxpayDirectAppId),
		Mchid:       wxpayCore.String(operation_setting.GetPaymentSetting().WxpayDirectMchId),
		Description: wxpayCore.String(fmt.Sprintf("TUC%d", req.Amount)),
		OutTradeNo:  wxpayCore.String(tradeNo),
		NotifyUrl:   wxpayCore.String(notifyUrl.String()),
		Amount: &wxpayNative.Amount{
			Total:    wxpayCore.Int64(decimal.NewFromFloat(payMoney).Shift(2).IntPart()),
			Currency: wxpayCore.String("CNY"),
		},
	})
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Wxpay direct failed to start payment user_id=%d trade_no=%s amount=%d error=%q", id, tradeNo, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	if rsp == nil || rsp.CodeUrl == nil || *rsp.CodeUrl == "" {
		logger.LogError(c.Request.Context(), common.LogText("Wxpay direct prepay rejected user_id=%d trade_no=%s amount=%d detail=nil or empty code_url", id, tradeNo, req.Amount))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	if err = insertDirectTopUp(c, id, req.Amount, payMoney, tradeNo, model.PaymentMethodWxpayDirect, model.PaymentProviderWxpayDirect); err != nil {
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Wxpay direct order created user_id=%d trade_no=%s amount=%d money=%.2f", id, tradeNo, req.Amount, payMoney))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"qrcode":   *rsp.CodeUrl,
			"trade_no": tradeNo,
			"money":    strconv.FormatFloat(payMoney, 'f', 2, 64),
		},
	})
}

// WxpayDirectNotify verifies and settles wechatpay direct payment
// notifications. Verification and decryption use the configured merchant
// public key and API v3 key.
func WxpayDirectNotify(c *gin.Context) {
	if !isWxpayDirectWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Wxpay direct webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	_, notifyHandler, err := buildWxpayDirectClients()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Wxpay direct webhook failed to build client path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	var transaction wxpayPayments.Transaction
	if _, err = notifyHandler.ParseNotifyRequest(c.Request.Context(), c.Request, &transaction); err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Wxpay direct webhook signature verification failed path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	tradeNo := ""
	if transaction.OutTradeNo != nil {
		tradeNo = *transaction.OutTradeNo
	}
	if transaction.TradeState != nil {
		logger.LogInfo(c.Request.Context(), common.LogText("Wxpay direct webhook received trade_no=%s trade_state=%s client_ip=%s", tradeNo, *transaction.TradeState, c.ClientIP()))
	}
	if tradeNo == "" {
		logger.LogWarn(c.Request.Context(), common.LogText("Wxpay direct webhook missing out_trade_no path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	if transaction.TradeState == nil || *transaction.TradeState != "SUCCESS" {
		// Non-success states (CLOSED, REVOKED, PAYERROR) leave the order
		// pending for manual completion or expiry; acknowledge the event.
		logger.LogInfo(c.Request.Context(), common.LogText("Wxpay direct webhook ignored non-success trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("success"))
		return
	}
	gatewayTradeNo := ""
	if transaction.TransactionId != nil {
		gatewayTradeNo = *transaction.TransactionId
	}
	// 进程内锁只是优化；重复/并发回调的正确性由 RechargeDirect 的
	// 数据库行锁 + 事务内状态校验保证（多实例部署下同样安全）。
	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)
	alreadyDone, err := model.RechargeDirect(tradeNo, model.PaymentProviderWxpayDirect, gatewayTradeNo, c.ClientIP())
	if err != nil {
		switch {
		case errors.Is(err, model.ErrTopUpNotFound):
			logger.LogWarn(c.Request.Context(), common.LogText("Wxpay direct callback order not found trade_no=%s gateway_trade_no=%s client_ip=%s", tradeNo, gatewayTradeNo, c.ClientIP()))
		case errors.Is(err, model.ErrPaymentMethodMismatch):
			logger.LogWarn(c.Request.Context(), common.LogText("Wxpay direct order payment gateway mismatch trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
		case errors.Is(err, model.ErrTopUpStatusInvalid):
			logger.LogWarn(c.Request.Context(), common.LogText("Wxpay direct order status invalid trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
		default:
			logger.LogError(c.Request.Context(), common.LogText("Wxpay direct top-up processing failed trade_no=%s client_ip=%s error=%q", tradeNo, c.ClientIP(), err.Error()))
		}
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	if alreadyDone {
		logger.LogInfo(c.Request.Context(), common.LogText("Wxpay direct duplicate callback ignored trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
	} else {
		logger.LogInfo(c.Request.Context(), common.LogText("Wxpay direct top-up succeeded trade_no=%s client_ip=%s", tradeNo, c.ClientIP()))
	}
	_, _ = c.Writer.Write([]byte("success"))
}

// GetDirectTopUpStatus lets the wallet UI poll whether its own direct
// top-up order has been settled by the gateway. Subscription purchases go
// through the same poller, so an unknown top-up falls back to the caller's
// own subscription order.
func GetDirectTopUpStatus(c *gin.Context) {
	tradeNo := c.Query("trade_no")
	if tradeNo == "" {
		common.ApiError(c, errors.New("trade_no is required"))
		return
	}
	userId := c.GetInt("id")
	topUp, err := model.GetTopUpByTradeNoAndUser(tradeNo, userId)
	if err == nil {
		common.ApiSuccess(c, gin.H{
			"trade_no": topUp.TradeNo,
			"status":   topUp.Status,
			"paid":     topUp.Status == common.TopUpStatusSuccess,
			"money":    topUp.Money,
		})
		return
	}
	if !errors.Is(err, model.ErrTopUpNotFound) && !errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiError(c, err)
		return
	}
	order, err := model.GetSubscriptionOrderStatusByTradeNoAndUser(tradeNo, userId)
	if err != nil {
		common.ApiError(c, model.ErrTopUpNotFound)
		return
	}
	common.ApiSuccess(c, gin.H{
		"trade_no": order.TradeNo,
		"status":   order.Status,
		"paid":     order.Status == common.TopUpStatusSuccess,
		"money":    order.Money,
	})
}
