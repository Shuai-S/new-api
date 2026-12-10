package controller

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	alipaySDK "github.com/smartwalle/alipay/v3"
	nsign "github.com/smartwalle/nsign"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func confirmPaymentComplianceForTest(t *testing.T) {
	t.Helper()
	paymentSetting := operation_setting.GetPaymentSetting()
	originalConfirmed := paymentSetting.ComplianceConfirmed
	originalTermsVersion := paymentSetting.ComplianceTermsVersion
	t.Cleanup(func() {
		paymentSetting.ComplianceConfirmed = originalConfirmed
		paymentSetting.ComplianceTermsVersion = originalTermsVersion
	})
	paymentSetting.ComplianceConfirmed = true
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
}

func TestStripeWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalAPISecret := setting.StripeApiSecret
	originalWebhookSecret := setting.StripeWebhookSecret
	originalPriceID := setting.StripePriceId
	t.Cleanup(func() {
		setting.StripeApiSecret = originalAPISecret
		setting.StripeWebhookSecret = originalWebhookSecret
		setting.StripePriceId = originalPriceID
	})

	setting.StripeWebhookSecret = ""
	setting.StripeApiSecret = "sk_test_123"
	setting.StripePriceId = "price_123"
	require.False(t, isStripeWebhookEnabled())

	setting.StripeWebhookSecret = "whsec_test"
	require.True(t, isStripeWebhookEnabled())

	setting.StripePriceId = ""
	require.False(t, isStripeWebhookEnabled())
}

func TestCreemWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalAPIKey := setting.CreemApiKey
	originalProducts := setting.CreemProducts
	originalWebhookSecret := setting.CreemWebhookSecret
	t.Cleanup(func() {
		setting.CreemApiKey = originalAPIKey
		setting.CreemProducts = originalProducts
		setting.CreemWebhookSecret = originalWebhookSecret
	})

	setting.CreemWebhookSecret = ""
	setting.CreemApiKey = "creem_api_key"
	setting.CreemProducts = `[{"productId":"prod_123"}]`
	require.False(t, isCreemWebhookEnabled())

	setting.CreemWebhookSecret = "creem_secret"
	require.True(t, isCreemWebhookEnabled())

	setting.CreemProducts = "[]"
	require.False(t, isCreemWebhookEnabled())
}

func TestWaffoWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalEnabled := setting.WaffoEnabled
	originalSandbox := setting.WaffoSandbox
	originalAPIKey := setting.WaffoApiKey
	originalPrivateKey := setting.WaffoPrivateKey
	originalPublicCert := setting.WaffoPublicCert
	originalSandboxAPIKey := setting.WaffoSandboxApiKey
	originalSandboxPrivateKey := setting.WaffoSandboxPrivateKey
	originalSandboxPublicCert := setting.WaffoSandboxPublicCert
	t.Cleanup(func() {
		setting.WaffoEnabled = originalEnabled
		setting.WaffoSandbox = originalSandbox
		setting.WaffoApiKey = originalAPIKey
		setting.WaffoPrivateKey = originalPrivateKey
		setting.WaffoPublicCert = originalPublicCert
		setting.WaffoSandboxApiKey = originalSandboxAPIKey
		setting.WaffoSandboxPrivateKey = originalSandboxPrivateKey
		setting.WaffoSandboxPublicCert = originalSandboxPublicCert
	})

	setting.WaffoEnabled = true
	setting.WaffoSandbox = false
	setting.WaffoApiKey = ""
	setting.WaffoPrivateKey = "private"
	setting.WaffoPublicCert = "public"
	require.False(t, isWaffoWebhookEnabled())

	setting.WaffoApiKey = "api"
	require.True(t, isWaffoWebhookEnabled())

	setting.WaffoEnabled = false
	require.False(t, isWaffoWebhookEnabled())

	setting.WaffoEnabled = true
	setting.WaffoSandbox = true
	setting.WaffoSandboxApiKey = ""
	setting.WaffoSandboxPrivateKey = "sandbox_private"
	setting.WaffoSandboxPublicCert = "sandbox_public"
	require.False(t, isWaffoWebhookEnabled())

	setting.WaffoSandboxApiKey = "sandbox_api"
	require.True(t, isWaffoWebhookEnabled())
}

func TestWaffoPancakeWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalMerchantID := setting.WaffoPancakeMerchantID
	originalPrivateKey := setting.WaffoPancakePrivateKey
	originalProductID := setting.WaffoPancakeProductID
	t.Cleanup(func() {
		setting.WaffoPancakeMerchantID = originalMerchantID
		setting.WaffoPancakePrivateKey = originalPrivateKey
		setting.WaffoPancakeProductID = originalProductID
	})

	// Presence of all three credentials enables the gateway. Webhook public
	// keys are bundled in the SDK and there is no separate Enabled toggle —
	// clear any of the three fields to disable.
	setting.WaffoPancakeMerchantID = ""
	setting.WaffoPancakePrivateKey = "private"
	setting.WaffoPancakeProductID = "product"
	require.False(t, isWaffoPancakeWebhookEnabled())

	setting.WaffoPancakeMerchantID = "merchant"
	require.True(t, isWaffoPancakeWebhookEnabled())

	setting.WaffoPancakeProductID = ""
	require.False(t, isWaffoPancakeWebhookEnabled())

	setting.WaffoPancakeProductID = "product"
	setting.WaffoPancakePrivateKey = ""
	require.False(t, isWaffoPancakeWebhookEnabled())
}

func TestEpayWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalPayAddress := operation_setting.PayAddress
	originalEpayID := operation_setting.EpayId
	originalEpayKey := operation_setting.EpayKey
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	originalPayMethods := operation_setting.PayMethods
	t.Cleanup(func() {
		operation_setting.PayAddress = originalPayAddress
		operation_setting.EpayId = originalEpayID
		operation_setting.EpayKey = originalEpayKey
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
		operation_setting.PayMethods = originalPayMethods
	})

	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.EpayKey = ""
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	require.False(t, isEpayWebhookEnabled())

	operation_setting.EpayKey = "epay_key"
	require.True(t, isEpayWebhookEnabled())

	operation_setting.PayMethods = nil
	require.False(t, isEpayWebhookEnabled())

	// RSA needs both keys, and the MD5 key no longer counts.
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeRSA
	paymentSetting.EpayMerchantPrivateKey = "merchant_private_key"
	paymentSetting.EpayPlatformPublicKey = ""
	require.False(t, isEpayWebhookEnabled())

	paymentSetting.EpayPlatformPublicKey = "platform_public_key"
	operation_setting.EpayKey = ""
	require.True(t, isEpayWebhookEnabled())
}

// epayCallbackCase is one callback sent to every Epay callback endpoint.
type epayCallbackCase struct {
	name         string
	params       map[string]string
	validPending bool
}

// setupEpayCallbackTest configures an Epay gateway and leaves model.DB nil:
// rejected callbacks and valid non-success events must never reach settlement,
// so an accidental attempt to settle fails the test.
func setupEpayCallbackTest(t *testing.T) {
	t.Helper()
	confirmPaymentComplianceForTest(t)
	originalPayAddress := operation_setting.PayAddress
	originalEpayID := operation_setting.EpayId
	originalEpayKey := operation_setting.EpayKey
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	originalPayMethods := operation_setting.PayMethods
	originalServerAddress := system_setting.ServerAddress
	originalDB := model.DB
	t.Cleanup(func() {
		operation_setting.PayAddress = originalPayAddress
		operation_setting.EpayId = originalEpayID
		operation_setting.EpayKey = originalEpayKey
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
		operation_setting.PayMethods = originalPayMethods
		system_setting.ServerAddress = originalServerAddress
		model.DB = originalDB
	})
	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	system_setting.ServerAddress = "https://dashboard.example.com"
	model.DB = nil
}

// assertEpayCallbacksVerifyBeforeSettlement sends each callback to the top-up
// and subscription endpoints by GET and POST. Only a valid pending callback is
// accepted; every other callback is rejected.
func assertEpayCallbacksVerifyBeforeSettlement(t *testing.T, cases []epayCallbackCase) {
	t.Helper()
	endpoints := []struct {
		name             string
		path             string
		handler          gin.HandlerFunc
		status           int
		rejectedBody     string
		pendingBody      string
		rejectedLocation string
		pendingLocation  string
	}{
		{
			name: "topup notify", path: "/api/user/epay/notify", handler: EpayNotify,
			status: http.StatusOK, rejectedBody: "fail", pendingBody: "success",
		},
		{
			name: "subscription notify", path: "/api/subscription/epay/notify", handler: SubscriptionEpayNotify,
			status: http.StatusOK, rejectedBody: "fail", pendingBody: "fail",
		},
		{
			name: "subscription return", path: "/api/subscription/epay/return", handler: SubscriptionEpayReturn,
			status:           http.StatusFound,
			rejectedLocation: "https://dashboard.example.com/wallet?pay=fail",
			pendingLocation:  "https://dashboard.example.com/wallet?pay=pending",
		},
	}
	router := gin.New()
	for _, endpoint := range endpoints {
		router.Any(endpoint.path, endpoint.handler)
	}
	for _, endpoint := range endpoints {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			for _, tc := range cases {
				t.Run(endpoint.name+"/"+method+"/"+tc.name, func(t *testing.T) {
					params := url.Values{}
					for key, value := range tc.params {
						params.Set(key, value)
					}
					request := httptest.NewRequest(method, endpoint.path+"?"+params.Encode(), nil)
					if method == http.MethodPost {
						request = httptest.NewRequest(method, endpoint.path, strings.NewReader(params.Encode()))
						request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					}
					recorder := httptest.NewRecorder()
					require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
					assert.Equal(t, endpoint.status, recorder.Code)
					wantBody, wantLocation := endpoint.rejectedBody, endpoint.rejectedLocation
					if tc.validPending {
						wantBody, wantLocation = endpoint.pendingBody, endpoint.pendingLocation
					}
					if wantBody != "" {
						assert.Equal(t, wantBody, recorder.Body.String())
					}
					assert.Equal(t, wantLocation, recorder.Header().Get("Location"))
				})
			}
		}
	}
}

// newEpayRSAKeyPairForTest returns a throwaway key pair as single-line Base64
// text, the format Epay merchant consoles show.
func newEpayRSAKeyPairForTest(t *testing.T) (string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(privateDER), base64.StdEncoding.EncodeToString(publicDER)
}

func TestEpayCallbacksVerifyBeforeSettlement(t *testing.T) {
	setupEpayCallbackTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.EpayKey = "test-key"
	require.True(t, isEpayWebhookEnabled())

	// Both ambiguous maps below had this same valid signing string in v0.0.4.
	// This must fail because of parameter ambiguity, not a mismatched signature.
	ambiguousSign := epay.MD5String("money=1.00&name=item&out_trade_no=other&out_trade_no=order&pid=epay_id&trade_status=TRADE_SUCCESS&type=alipay", "test-key")
	pendingSign := epay.MD5String("money=1.00&name=item%26other&out_trade_no=order&pid=epay_id&trade_status=WAIT_BUYER_PAY&type=alipay", "test-key")
	rows := []struct {
		name         string
		productName  string
		tradeNo      string
		status       string
		sign         string
		validPending bool
	}{
		{"separator in product name", "item&out_trade_no=other", "order", epay.StatusTradeSuccess, ambiguousSign, false},
		{"separator in order number", "item", "other&out_trade_no=order", epay.StatusTradeSuccess, ambiguousSign, false},
		{"invalid signature", "item", "order", epay.StatusTradeSuccess, "invalid", false},
		{"missing signature", "item", "order", epay.StatusTradeSuccess, "", false},
		{"valid pending with literal percent escape", "item%26other", "order", "WAIT_BUYER_PAY", pendingSign, true},
	}
	cases := make([]epayCallbackCase, 0, len(rows))
	for _, row := range rows {
		params := map[string]string{
			"pid": "epay_id", "type": "alipay", "money": "1.00",
			"name": row.productName, "out_trade_no": row.tradeNo,
			"trade_status": row.status, "sign_type": "MD5",
		}
		if row.sign != "" {
			params["sign"] = row.sign
		}
		cases = append(cases, epayCallbackCase{name: row.name, params: params, validPending: row.validPending})
	}
	assertEpayCallbacksVerifyBeforeSettlement(t, cases)
}

func TestEpayRSAModeSignsOrdersAndVerifiesCallbacks(t *testing.T) {
	setupEpayCallbackTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	merchantPrivateKey, merchantPublicKey := newEpayRSAKeyPairForTest(t)
	platformPrivateKey, platformPublicKey := newEpayRSAKeyPairForTest(t)
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeRSA
	// A leftover MD5 key must not be accepted once RSA is selected.
	operation_setting.EpayKey = "test-key"
	paymentSetting.EpayMerchantPrivateKey = merchantPrivateKey
	paymentSetting.EpayPlatformPublicKey = platformPublicKey
	require.True(t, isEpayWebhookEnabled())

	client := GetEpayClient()
	require.NotNil(t, client)
	notifyURL, err := url.Parse("https://dashboard.example.com/api/user/epay/notify")
	require.NoError(t, err)
	returnURL, err := url.Parse("https://dashboard.example.com/usage-logs")
	require.NoError(t, err)
	paymentURL, order, err := client.Purchase(&epay.PurchaseArgs{
		Type: "alipay", ServiceTradeNo: "order", Name: "TUC1", Money: "1.00",
		Device: epay.PC, NotifyUrl: notifyURL, ReturnUrl: returnURL,
	})
	require.NoError(t, err)
	assert.Equal(t, "https://pay.example.com/api/pay/submit", paymentURL)
	assert.Equal(t, epay.SignTypeRSA, order["sign_type"])

	// The platform side holds the merchant public key and signs callbacks with its own private key.
	platform, err := epay.NewClient(&epay.Config{
		PartnerID: "epay_id", SignType: epay.SignTypeRSA,
		MerchantPrivateKey: platformPrivateKey, PlatformPublicKey: merchantPublicKey,
	}, "https://pay.example.com")
	require.NoError(t, err)
	verifiedOrder, err := platform.Verify(order)
	require.NoError(t, err)
	assert.True(t, verifiedOrder.VerifyStatus)

	pending, err := platform.SignParams(map[string]string{
		"type": "alipay", "money": "1.00", "name": "item", "out_trade_no": "order", "trade_status": "WAIT_BUYER_PAY",
	})
	require.NoError(t, err)
	paidFields := map[string]string{
		"type": "alipay", "money": "1.00", "name": "item", "out_trade_no": "order", "trade_status": epay.StatusTradeSuccess,
	}
	paid, err := platform.SignParams(paidFields)
	require.NoError(t, err)
	tampered := maps.Clone(paid)
	tampered["money"] = "100.00"
	merchantSigned, err := client.SignParams(paidFields)
	require.NoError(t, err)
	md5Client, err := epay.NewClient(&epay.Config{PartnerID: "epay_id", Key: "test-key"}, "https://pay.example.com")
	require.NoError(t, err)
	md5Signed, err := md5Client.SignParams(paidFields)
	require.NoError(t, err)
	unsigned := maps.Clone(paid)
	delete(unsigned, "sign")

	assertEpayCallbacksVerifyBeforeSettlement(t, []epayCallbackCase{
		{name: "valid pending signed by platform", params: pending, validPending: true},
		{name: "tampered amount", params: tampered},
		{name: "signed with merchant key", params: merchantSigned},
		{name: "MD5 signature in RSA mode", params: md5Signed},
		{name: "missing signature", params: unsigned},
	})
}

func TestUpdateOptionValidatesEpaySignSettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	originalOptionMap := common.OptionMap
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	t.Cleanup(func() {
		common.OptionMap = originalOptionMap
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
	})
	// A site upgraded from an MD5-only release has no saved RSA settings.
	common.OptionMap = map[string]string{
		operation_setting.EpaySignTypeOptionKey:           operation_setting.EpaySignTypeMD5,
		operation_setting.EpayMerchantPrivateKeyOptionKey: "",
		operation_setting.EpayPlatformPublicKeyOptionKey:  "",
	}
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	paymentSetting.EpayMerchantPrivateKey = ""
	paymentSetting.EpayPlatformPublicKey = ""
	signTypeKey := operation_setting.EpaySignTypeOptionKey
	privateKeyKey := operation_setting.EpayMerchantPrivateKeyOptionKey
	publicKeyKey := operation_setting.EpayPlatformPublicKeyOptionKey
	merchantPrivateKey, _ := newEpayRSAKeyPairForTest(t)
	_, platformPublicKey := newEpayRSAKeyPairForTest(t)
	const privateKeyError = "The Epay merchant private key is missing or invalid"
	const publicKeyError = "The Epay platform public key is missing or invalid"

	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"unknown signature type", signTypeKey, "SHA1", "Epay signature type must be MD5 or RSA"},
		{"RSA before keys are saved", signTypeKey, "RSA", privateKeyError},
		{"malformed private key", privateKeyKey, "not a key", privateKeyError},
		{"public key in the private key field", privateKeyKey, platformPublicKey, privateKeyError},
		{"save private key", privateKeyKey, merchantPrivateKey, ""},
		{"RSA before the public key is saved", signTypeKey, "RSA", publicKeyError},
		{"private key in the public key field", publicKeyKey, merchantPrivateKey, publicKeyError},
		{"save public key", publicKeyKey, platformPublicKey, ""},
		{"switch to RSA", signTypeKey, "RSA", ""},
		{"clear private key while RSA is active", privateKeyKey, "", privateKeyError},
		{"switch back to MD5", signTypeKey, "MD5", ""},
	}
	for _, step := range steps {
		err := model.UpdateOption(step.key, step.value)
		if step.wantError == "" {
			require.NoError(t, err, step.name)
			continue
		}
		require.Error(t, err, step.name)
		assert.Equal(t, step.wantError, err.Error(), step.name)
	}
	assert.Equal(t, operation_setting.EpaySignTypeMD5, paymentSetting.EpaySignType)
	assert.Equal(t, merchantPrivateKey, paymentSetting.EpayMerchantPrivateKey)
	assert.Equal(t, platformPublicKey, paymentSetting.EpayPlatformPublicKey)

	// The private key is never sent back to the settings page; the public key may be.
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(context)
	var response struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	returned := make(map[string]string, len(response.Data))
	for _, option := range response.Data {
		returned[option.Key] = option.Value
	}
	assert.Equal(t, operation_setting.EpaySignTypeMD5, returned[signTypeKey])
	assert.Equal(t, platformPublicKey, returned[publicKeyKey])
	assert.NotContains(t, returned, privateKeyKey)
}

// setupDirectChannelForTest snapshots every payment setting (including the
// compliance gate) and restores them at cleanup, so direct-pay tests never
// leak credentials across cases.
func setupDirectChannelForTest(t *testing.T) *operation_setting.PaymentSetting {
	t.Helper()
	paymentSetting := operation_setting.GetPaymentSetting()
	originals := *paymentSetting
	t.Cleanup(func() { *paymentSetting = originals })
	paymentSetting.ComplianceConfirmed = true
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	return paymentSetting
}

// newDirectRSAKeyPairForTest returns a throwaway key pair: the parsed key
// object for signing test callbacks plus the single-line Base64 texts saved in
// settings (PKCS8 private, PKIX public), the format merchant consoles show.
func newDirectRSAKeyPairForTest(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	return key, base64.StdEncoding.EncodeToString(privateDER), base64.StdEncoding.EncodeToString(publicDER)
}

// newAlipayDirectTestSigner signs forged gateway callbacks the same way the
// Alipay gateway signs real ones (RSA2 over the sorted form fields).
func newAlipayDirectTestSigner(privateKey *rsa.PrivateKey) nsign.Signer {
	return nsign.New(
		nsign.WithMethod(nsign.NewRSAMethod(crypto.SHA256, privateKey, nil)),
		nsign.WithEncoder(alipaySDK.Encoder{}),
	)
}

// newAlipayDirectNotificationForTest signs the given callback fields and
// returns them as form values, mirroring the gateway POST body.
func newAlipayDirectNotificationForTest(t *testing.T, signer nsign.Signer, fields map[string]string) url.Values {
	t.Helper()
	values := url.Values{}
	for key, value := range fields {
		values.Set(key, value)
	}
	values.Set("sign_type", "RSA2")
	sign, err := signer.SignValues(values, nsign.WithIgnore("sign", "sign_type", "alipay_cert_sn"))
	require.NoError(t, err)
	values.Set("sign", base64.StdEncoding.EncodeToString(sign))
	return values
}

// newWxpayDirectNotificationForTest builds a wechatpay callback request whose
// header signature and resource encryption mirror a real gateway notification.
func newWxpayDirectNotificationForTest(t *testing.T, platformKey *rsa.PrivateKey, serial string, apiV3Key string, transaction map[string]any, resourceNonce string) *http.Request {
	t.Helper()
	plaintext, err := common.Marshal(transaction)
	require.NoError(t, err)
	block, err := aes.NewCipher([]byte(apiV3Key))
	require.NoError(t, err)
	gcm, err := cipher.NewGCM(block)
	require.NoError(t, err)
	ciphertext := gcm.Seal(nil, []byte(resourceNonce), plaintext, []byte("transaction"))
	body := fmt.Sprintf(`{"id":"evt-test","event_type":"TRANSACTION.SUCCESS","resource_type":"encrypt-resource","summary":"Payment successful","resource":{"original_type":"transaction","algorithm":"AEAD_AES_256_GCM","ciphertext":"%s","associated_data":"transaction","nonce":"%s"}}`,
		base64.StdEncoding.EncodeToString(ciphertext), resourceNonce)
	timestamp := time.Now().Unix()
	nonce := "test-notify-nonce"
	message := fmt.Sprintf("%d\n%s\n%s\n", timestamp, nonce, body)
	digest := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, platformKey, crypto.SHA256, digest[:])
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/api/wxpay_direct/webhook", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Wechatpay-Timestamp", strconv.FormatInt(timestamp, 10))
	request.Header.Set("Wechatpay-Nonce", nonce)
	request.Header.Set("Wechatpay-Serial", serial)
	request.Header.Set("Wechatpay-Signature", base64.StdEncoding.EncodeToString(signature))
	return request
}

func TestDirectWebhookEnabledRequiresTopUpAndConfig(t *testing.T) {
	paymentSetting := setupDirectChannelForTest(t)
	_, privateText, publicText := newDirectRSAKeyPairForTest(t)

	paymentSetting.AlipayDirectEnabled = true
	paymentSetting.AlipayDirectAppId = "2021000123456789"
	paymentSetting.AlipayDirectPrivateKey = ""
	paymentSetting.AlipayDirectAlipayPublicKey = ""
	require.False(t, isAlipayDirectTopUpEnabled())
	paymentSetting.AlipayDirectPrivateKey = privateText
	require.False(t, isAlipayDirectTopUpEnabled())
	paymentSetting.AlipayDirectAlipayPublicKey = publicText
	require.True(t, isAlipayDirectTopUpEnabled())
	require.True(t, isAlipayDirectWebhookEnabled())

	// The compliance gate comes first for both channels.
	paymentSetting.ComplianceConfirmed = false
	require.False(t, isAlipayDirectTopUpEnabled())
	require.False(t, isWxpayDirectTopUpEnabled())
	paymentSetting.ComplianceConfirmed = true

	paymentSetting.WxpayDirectEnabled = true
	paymentSetting.WxpayDirectAppId = "wx1234567890"
	paymentSetting.WxpayDirectMchId = "1900000001"
	paymentSetting.WxpayDirectApiV3Key = "0123456789abcdef0123456789abcdef"
	paymentSetting.WxpayDirectCertSerial = "5157F09EFDC096DE15EBE81A470FFA19A3F9CF28"
	paymentSetting.WxpayDirectPrivateKey = privateText
	paymentSetting.WxpayDirectPublicKey = ""
	paymentSetting.WxpayDirectPublicKeyId = ""
	require.False(t, isWxpayDirectTopUpEnabled())
	paymentSetting.WxpayDirectPublicKey = publicText
	require.False(t, isWxpayDirectTopUpEnabled())
	paymentSetting.WxpayDirectPublicKeyId = "PUB_KEY_ID_011412345678"
	require.True(t, isWxpayDirectTopUpEnabled())
	require.True(t, isWxpayDirectWebhookEnabled())
}

func TestUpdateOptionValidatesAlipayDirectSettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	originalOptionMap := common.OptionMap
	paymentSetting := setupDirectChannelForTest(t)
	t.Cleanup(func() { common.OptionMap = originalOptionMap })
	paymentSetting.AlipayDirectEnabled = false
	paymentSetting.AlipayDirectAppId = ""
	paymentSetting.AlipayDirectPrivateKey = ""
	paymentSetting.AlipayDirectAlipayPublicKey = ""
	common.OptionMap = map[string]string{
		operation_setting.AlipayDirectEnabledOptionKey:         "false",
		operation_setting.AlipayDirectAppIdOptionKey:           "",
		operation_setting.AlipayDirectPrivateKeyOptionKey:      "",
		operation_setting.AlipayDirectAlipayPublicKeyOptionKey: "",
	}
	enabledKey := operation_setting.AlipayDirectEnabledOptionKey
	appIdKey := operation_setting.AlipayDirectAppIdOptionKey
	privateKeyKey := operation_setting.AlipayDirectPrivateKeyOptionKey
	publicKeyKey := operation_setting.AlipayDirectAlipayPublicKeyOptionKey
	_, merchantPrivateKey, alipayPublicKey := newDirectRSAKeyPairForTest(t)
	const appIdError = "The Alipay direct-pay app id and merchant private key are required"
	const privateKeyError = "The Alipay direct-pay merchant private key is missing or invalid"
	const publicKeyError = "The Alipay direct-pay public key is missing or invalid"

	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"save app id while disabled", appIdKey, "2021000123456789", ""},
		{"malformed private key while disabled", privateKeyKey, "not a key", privateKeyError},
		{"save private key while disabled", privateKeyKey, merchantPrivateKey, ""},
		{"malformed public key while disabled", publicKeyKey, "not a key", publicKeyError},
		{"save public key while disabled", publicKeyKey, alipayPublicKey, ""},
		{"enable with full credentials", enabledKey, "true", ""},
		{"clear private key while enabled", privateKeyKey, "", appIdError},
		{"disable again", enabledKey, "false", ""},
	}
	for _, step := range steps {
		err := model.UpdateOption(step.key, step.value)
		if step.wantError == "" {
			require.NoError(t, err, step.name)
			continue
		}
		require.Error(t, err, step.name)
		assert.Equal(t, step.wantError, err.Error(), step.name)
	}
	assert.Equal(t, "2021000123456789", paymentSetting.AlipayDirectAppId)
	assert.Equal(t, merchantPrivateKey, paymentSetting.AlipayDirectPrivateKey)
	assert.Equal(t, alipayPublicKey, paymentSetting.AlipayDirectAlipayPublicKey)
	assert.False(t, paymentSetting.AlipayDirectEnabled)

	// The private key is never sent back to the settings page; the public key may be.
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(context)
	var response struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	returned := make(map[string]string, len(response.Data))
	for _, option := range response.Data {
		returned[option.Key] = option.Value
	}
	assert.Equal(t, "2021000123456789", returned[appIdKey])
	assert.Equal(t, alipayPublicKey, returned[publicKeyKey])
	assert.NotContains(t, returned, privateKeyKey)
}

func TestUpdateOptionValidatesWxpayDirectSettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	originalOptionMap := common.OptionMap
	paymentSetting := setupDirectChannelForTest(t)
	t.Cleanup(func() { common.OptionMap = originalOptionMap })
	paymentSetting.WxpayDirectEnabled = false
	paymentSetting.WxpayDirectAppId = ""
	paymentSetting.WxpayDirectMchId = ""
	paymentSetting.WxpayDirectApiV3Key = ""
	paymentSetting.WxpayDirectCertSerial = ""
	paymentSetting.WxpayDirectPrivateKey = ""
	paymentSetting.WxpayDirectPublicKey = ""
	paymentSetting.WxpayDirectPublicKeyId = ""
	common.OptionMap = map[string]string{
		operation_setting.WxpayDirectEnabledOptionKey:     "false",
		operation_setting.WxpayDirectAppIdOptionKey:       "",
		operation_setting.WxpayDirectMchIdOptionKey:       "",
		operation_setting.WxpayDirectApiV3KeyOptionKey:    "",
		operation_setting.WxpayDirectCertSerialOptionKey:  "",
		operation_setting.WxpayDirectPrivateKeyOptionKey:  "",
		operation_setting.WxpayDirectPublicKeyOptionKey:   "",
		operation_setting.WxpayDirectPublicKeyIdOptionKey: "",
	}
	enabledKey := operation_setting.WxpayDirectEnabledOptionKey
	appIdKey := operation_setting.WxpayDirectAppIdOptionKey
	apiV3KeyKey := operation_setting.WxpayDirectApiV3KeyOptionKey
	certSerialKey := operation_setting.WxpayDirectCertSerialOptionKey
	mchIdKey := operation_setting.WxpayDirectMchIdOptionKey
	privateKeyKey := operation_setting.WxpayDirectPrivateKeyOptionKey
	publicKeyKey := operation_setting.WxpayDirectPublicKeyOptionKey
	publicKeyIdKey := operation_setting.WxpayDirectPublicKeyIdOptionKey
	_, merchantPrivateKey, platformPublicKey := newDirectRSAKeyPairForTest(t)
	const privateKeyError = "The Wxpay direct-pay merchant private key is missing or invalid"
	const publicKeyError = "The Wxpay direct-pay public key is missing or invalid"

	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"save app id while disabled", appIdKey, "wx1234567890", ""},
		{"save mch id while disabled", mchIdKey, "1900000001", ""},
		{"save api v3 key while disabled", apiV3KeyKey, "0123456789abcdef0123456789abcdef", ""},
		{"save cert serial while disabled", certSerialKey, "5157F09EFDC096DE15EBE81A470FFA19A3F9CF28", ""},
		{"save public key id while disabled", publicKeyIdKey, "PUB_KEY_ID_011412345678", ""},
		{"malformed private key while disabled", privateKeyKey, "not a key", privateKeyError},
		{"save private key while disabled", privateKeyKey, merchantPrivateKey, ""},
		{"malformed public key while disabled", publicKeyKey, "not a key", publicKeyError},
		{"save public key while disabled", publicKeyKey, platformPublicKey, ""},
		{"enable with full credentials", enabledKey, "true", ""},
		{"clear api v3 key while enabled", apiV3KeyKey, "", "The Wxpay direct-pay api v3 key is required"},
		{"disable again", enabledKey, "false", ""},
	}
	for _, step := range steps {
		err := model.UpdateOption(step.key, step.value)
		if step.wantError == "" {
			require.NoError(t, err, step.name)
			continue
		}
		require.Error(t, err, step.name)
		assert.Equal(t, step.wantError, err.Error(), step.name)
	}
	assert.Equal(t, platformPublicKey, paymentSetting.WxpayDirectPublicKey)
	assert.False(t, paymentSetting.WxpayDirectEnabled)

	// The api v3 key and private key are never sent back; the public key may be.
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(context)
	var response struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	returned := make(map[string]string, len(response.Data))
	for _, option := range response.Data {
		returned[option.Key] = option.Value
	}
	assert.Equal(t, "wx1234567890", returned[appIdKey])
	assert.Equal(t, platformPublicKey, returned[publicKeyKey])
	assert.NotContains(t, returned, privateKeyKey)
	assert.NotContains(t, returned, apiV3KeyKey)
}

// assertAlipayDirectCallback posts a signed form callback to the webhook and
// checks the gateway-style body response.
func assertAlipayDirectCallback(t *testing.T, values url.Values, wantBody string) {
	t.Helper()
	router := gin.New()
	router.POST("/api/alipay_direct/webhook", AlipayDirectNotify)
	request := httptest.NewRequest(http.MethodPost, "/api/alipay_direct/webhook", strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, wantBody, recorder.Body.String())
}

func TestAlipayDirectWebhookRejectsInvalidPayloads(t *testing.T) {
	paymentSetting := setupDirectChannelForTest(t)
	// model.DB stays nil: a callback that slips past verification would panic
	// the moment it tries to settle the order, failing the test.
	originalDB := model.DB
	model.DB = nil
	t.Cleanup(func() { model.DB = originalDB })
	paymentSetting.AlipayDirectEnabled = true
	paymentSetting.AlipayDirectAppId = "2021000123456789"
	privateKey, privateText, publicText := newDirectRSAKeyPairForTest(t)
	paymentSetting.AlipayDirectPrivateKey = privateText
	paymentSetting.AlipayDirectAlipayPublicKey = publicText
	signer := newAlipayDirectTestSigner(privateKey)

	fields := map[string]string{
		"app_id": "2021000123456789", "trade_no": "2024120922001400001",
		"out_trade_no": "ALIDIRECTREJECT", "trade_status": string(alipaySDK.TradeStatusSuccess),
		"total_amount": "10.00", "gmt_payment": "2024-12-09 22:00:00",
	}
	unsigned := newAlipayDirectNotificationForTest(t, signer, fields)
	unsigned.Del("sign")
	tamperedValues := newAlipayDirectNotificationForTest(t, signer, fields)
	tamperedValues.Set("total_amount", "100.00")
	invalidSign := newAlipayDirectNotificationForTest(t, signer, fields)
	invalidSign.Set("sign", "invalid-signature")
	crossApp := fields
	crossApp["app_id"] = "2099000000000000"
	crossAppValues := newAlipayDirectNotificationForTest(t, signer, crossApp)

	assertAlipayDirectCallback(t, unsigned, "fail")
	assertAlipayDirectCallback(t, tamperedValues, "fail")
	assertAlipayDirectCallback(t, invalidSign, "fail")
	assertAlipayDirectCallback(t, crossAppValues, "fail")
}

func TestAlipayDirectWebhookSettlesOrderOnValidCallback(t *testing.T) {
	paymentSetting := setupDirectChannelForTest(t)
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.Log{}))
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	paymentSetting.AlipayDirectEnabled = true
	paymentSetting.AlipayDirectAppId = "2021000123456789"
	privateKey, privateText, publicText := newDirectRSAKeyPairForTest(t)
	paymentSetting.AlipayDirectPrivateKey = privateText
	paymentSetting.AlipayDirectAlipayPublicKey = publicText
	signer := newAlipayDirectTestSigner(privateKey)

	user := &model.User{Id: 501, Username: "alipay_direct_user", Status: common.UserStatusEnabled, Quota: 0}
	require.NoError(t, db.Create(user).Error)
	topUp := &model.TopUp{
		UserId: user.Id, Amount: 2, Money: 10.0, TradeNo: "ALIDIRECTSETTLE",
		PaymentMethod: model.PaymentMethodAlipayDirect, PaymentProvider: model.PaymentProviderAlipayDirect,
		CreateTime: common.GetTimestamp(), Status: common.TopUpStatusPending,
	}
	require.NoError(t, db.Create(topUp).Error)

	fields := map[string]string{
		"app_id": "2021000123456789", "trade_no": "2024120922001400001",
		"out_trade_no": "ALIDIRECTSETTLE", "trade_status": string(alipaySDK.TradeStatusSuccess),
		"total_amount": "10.00", "gmt_payment": "2024-12-09 22:00:00",
	}
	assertAlipayDirectCallback(t, newAlipayDirectNotificationForTest(t, signer, fields), "success")

	reloaded := model.GetTopUpByTradeNo("ALIDIRECTSETTLE")
	require.NotNil(t, reloaded)
	assert.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
	assert.Equal(t, "2024120922001400001", reloaded.GatewayTradeNo)
	assert.NotZero(t, reloaded.CompleteTime)
	var quota int
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Select("quota").Scan(&quota).Error)
	assert.Equal(t, 2*500000, quota)

	// A replayed callback is acknowledged but must not credit the user twice.
	assertAlipayDirectCallback(t, newAlipayDirectNotificationForTest(t, signer, fields), "success")
	var quotaAfterReplay int
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Select("quota").Scan(&quotaAfterReplay).Error)
	assert.Equal(t, 2*500000, quotaAfterReplay)
}

func TestWxpayDirectWebhookRejectsInvalidPayloads(t *testing.T) {
	paymentSetting := setupDirectChannelForTest(t)
	// model.DB stays nil: a callback that slips past verification would panic
	// the moment it tries to settle the order, failing the test.
	originalDB := model.DB
	model.DB = nil
	t.Cleanup(func() { model.DB = originalDB })
	paymentSetting.WxpayDirectEnabled = true
	paymentSetting.WxpayDirectAppId = "wx1234567890"
	paymentSetting.WxpayDirectMchId = "1900000001"
	paymentSetting.WxpayDirectApiV3Key = "0123456789abcdef0123456789abcdef"
	paymentSetting.WxpayDirectCertSerial = "5157F09EFDC096DE15EBE81A470FFA19A3F9CF28"
	platformKey, privateText, publicText := newDirectRSAKeyPairForTest(t)
	paymentSetting.WxpayDirectPrivateKey = privateText
	paymentSetting.WxpayDirectPublicKey = publicText
	paymentSetting.WxpayDirectPublicKeyId = "PUB_KEY_ID_011412345678"
	router := gin.New()
	router.POST("/api/wxpay_direct/webhook", WxpayDirectNotify)
	post := func(request *http.Request) string {
		recorder := httptest.NewRecorder()
		require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
		assert.Equal(t, http.StatusOK, recorder.Code)
		return recorder.Body.String()
	}

	transaction := map[string]any{
		"mchid": "1900000001", "out_trade_no": "WXPAYDIRECTREJECT",
		"transaction_id": "4210001234202412091234567899", "trade_state": "SUCCESS",
		"amount": map[string]any{"total": 1000, "currency": "CNY"},
	}
	// Missing headers fail before any settlement attempt.
	bare := httptest.NewRequest(http.MethodPost, "/api/wxpay_direct/webhook", strings.NewReader("{}"))
	bare.Header.Set("Content-Type", "application/json")
	assert.Equal(t, "fail", post(bare))

	expired := newWxpayDirectNotificationForTest(t, platformKey, "PUB_KEY_ID_011412345678", "0123456789abcdef0123456789abcdef", transaction, "0123456789ab")
	expired.Header.Set("Wechatpay-Timestamp", strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10))
	assert.Equal(t, "fail", post(expired))

	// A validly signed CLOSED event is acknowledged without settling.
	closedTransaction := maps.Clone(transaction)
	closedTransaction["trade_state"] = "CLOSED"
	closed := newWxpayDirectNotificationForTest(t, platformKey, "PUB_KEY_ID_011412345678", "0123456789abcdef0123456789abcdef", closedTransaction, "0123456789ab")
	assert.Equal(t, "success", post(closed))
}

func TestWxpayDirectWebhookSettlesOrderOnValidCallback(t *testing.T) {
	paymentSetting := setupDirectChannelForTest(t)
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.Log{}))
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	paymentSetting.WxpayDirectEnabled = true
	paymentSetting.WxpayDirectAppId = "wx1234567890"
	paymentSetting.WxpayDirectMchId = "1900000001"
	paymentSetting.WxpayDirectApiV3Key = "0123456789abcdef0123456789abcdef"
	paymentSetting.WxpayDirectCertSerial = "5157F09EFDC096DE15EBE81A470FFA19A3F9CF28"
	platformKey, privateText, publicText := newDirectRSAKeyPairForTest(t)
	paymentSetting.WxpayDirectPrivateKey = privateText
	paymentSetting.WxpayDirectPublicKey = publicText
	serial := "PUB_KEY_ID_011412345678"
	paymentSetting.WxpayDirectPublicKeyId = serial

	user := &model.User{Id: 501, Username: "wxpay_direct_user", Status: common.UserStatusEnabled, Quota: 0}
	require.NoError(t, db.Create(user).Error)
	tradeNo := "WXPAYDIRECTSETTLE"
	topUp := &model.TopUp{
		UserId: user.Id, Amount: 2, Money: 10.0, TradeNo: tradeNo,
		PaymentMethod: model.PaymentMethodWxpayDirect, PaymentProvider: model.PaymentProviderWxpayDirect,
		CreateTime: common.GetTimestamp(), Status: common.TopUpStatusPending,
	}
	require.NoError(t, db.Create(topUp).Error)

	transaction := map[string]any{
		"mchid": "1900000001", "out_trade_no": tradeNo,
		"transaction_id": "4210001234202412091234567890", "trade_state": "SUCCESS",
		"amount": map[string]any{"total": 1000, "currency": "CNY"},
	}
	request := newWxpayDirectNotificationForTest(t, platformKey, serial, paymentSetting.WxpayDirectApiV3Key, transaction, "0123456789ab")
	router := gin.New()
	router.POST("/api/wxpay_direct/webhook", WxpayDirectNotify)
	recorder := httptest.NewRecorder()
	require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "success", recorder.Body.String())

	reloaded := model.GetTopUpByTradeNo(tradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
	assert.Equal(t, "4210001234202412091234567890", reloaded.GatewayTradeNo)
	var quota int
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Select("quota").Scan(&quota).Error)
	assert.Equal(t, 2*500000, quota)

	// A replayed callback is acknowledged but must not credit the user twice.
	replay := newWxpayDirectNotificationForTest(t, platformKey, serial, paymentSetting.WxpayDirectApiV3Key, transaction, "0123456789ab")
	replayRecorder := httptest.NewRecorder()
	require.NotPanics(t, func() { router.ServeHTTP(replayRecorder, replay) })
	assert.Equal(t, "success", replayRecorder.Body.String())
	var quotaAfterReplay int
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Select("quota").Scan(&quotaAfterReplay).Error)
	assert.Equal(t, 2*500000, quotaAfterReplay)
}

func TestDirectPayHandlersRejectDisabledChannel(t *testing.T) {
	paymentSetting := setupDirectChannelForTest(t)
	paymentSetting.AlipayDirectEnabled = false
	paymentSetting.WxpayDirectEnabled = false
	router := gin.New()
	router.POST("/alipay/pay", RequestAlipayDirectPay)
	router.POST("/wxpay/pay", RequestWxpayDirectPay)
	for _, path := range []string{"/alipay/pay", "/wxpay/pay"} {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"amount":10}`))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "Payment method does not exist")
	}

	// Enabled channels still stay hidden until the credential set is complete.
	paymentSetting.AlipayDirectEnabled = true
	paymentSetting.AlipayDirectAppId = ""
	request := httptest.NewRequest(http.MethodPost, "/alipay/pay", strings.NewReader(`{"amount":10}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
	assert.Contains(t, recorder.Body.String(), "Payment method does not exist")
}
