package operation_setting

import (
	"crypto/rsa"
	"strings"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/smartwalle/alipay/v3"
	"github.com/smartwalle/ncrypto"
	"github.com/wechatpay-apiv3/wechatpay-go/utils"
)

type PaymentSetting struct {
	AmountOptions  []int           `json:"amount_options"`
	AmountDiscount map[int]float64 `json:"amount_discount"` // 充值金额对应的折扣，例如 100 元 0.9 表示 100 元充值享受 9 折优惠

	ComplianceConfirmed    bool   `json:"compliance_confirmed"`
	ComplianceTermsVersion string `json:"compliance_terms_version"`
	ComplianceConfirmedAt  int64  `json:"compliance_confirmed_at"`
	ComplianceConfirmedBy  int    `json:"compliance_confirmed_by"`
	ComplianceConfirmedIP  string `json:"compliance_confirmed_ip"`

	// 易支付签名方式：MD5 使用 EpayKey；RSA 使用商户私钥签名请求、平台公钥验证回调。
	EpaySignType           string `json:"epay_sign_type"`
	EpayMerchantPrivateKey string `json:"epay_merchant_private_key"`
	EpayPlatformPublicKey  string `json:"epay_platform_public_key"`

	// 原生支付宝直连（当面付预下单，站内展示二维码）。
	AlipayDirectEnabled         bool   `json:"alipay_direct_enabled"`
	AlipayDirectAppId           string `json:"alipay_direct_app_id"`
	AlipayDirectPrivateKey      string `json:"alipay_direct_private_key"`
	AlipayDirectAlipayPublicKey string `json:"alipay_direct_alipay_public_key"`
	AlipayDirectMinTopUp        int    `json:"alipay_direct_min_topup"`

	// 原生微信支付直连（Native 扫码，商户公钥验签模式）。
	WxpayDirectEnabled     bool   `json:"wxpay_direct_enabled"`
	WxpayDirectAppId       string `json:"wxpay_direct_app_id"`
	WxpayDirectMchId       string `json:"wxpay_direct_mch_id"`
	WxpayDirectApiV3Key    string `json:"wxpay_direct_api_v3_key"`
	WxpayDirectCertSerial  string `json:"wxpay_direct_cert_serial"`
	WxpayDirectPrivateKey  string `json:"wxpay_direct_private_key"`
	WxpayDirectPublicKey   string `json:"wxpay_direct_public_key"`
	WxpayDirectPublicKeyId string `json:"wxpay_direct_public_key_id"`
	WxpayDirectMinTopUp    int    `json:"wxpay_direct_min_topup"`
}

const CurrentComplianceTermsVersion = "v1"

const (
	EpaySignTypeMD5 = "MD5"
	EpaySignTypeRSA = "RSA"

	EpaySignTypeOptionKey           = "payment_setting.epay_sign_type"
	EpayMerchantPrivateKeyOptionKey = "payment_setting.epay_merchant_private_key"
	EpayPlatformPublicKeyOptionKey  = "payment_setting.epay_platform_public_key"

	AlipayDirectEnabledOptionKey         = "payment_setting.alipay_direct_enabled"
	AlipayDirectAppIdOptionKey           = "payment_setting.alipay_direct_app_id"
	AlipayDirectPrivateKeyOptionKey      = "payment_setting.alipay_direct_private_key"
	AlipayDirectAlipayPublicKeyOptionKey = "payment_setting.alipay_direct_alipay_public_key"
	AlipayDirectMinTopUpOptionKey        = "payment_setting.alipay_direct_min_topup"

	WxpayDirectEnabledOptionKey     = "payment_setting.wxpay_direct_enabled"
	WxpayDirectAppIdOptionKey       = "payment_setting.wxpay_direct_app_id"
	WxpayDirectMchIdOptionKey       = "payment_setting.wxpay_direct_mch_id"
	WxpayDirectApiV3KeyOptionKey    = "payment_setting.wxpay_direct_api_v3_key"
	WxpayDirectCertSerialOptionKey  = "payment_setting.wxpay_direct_cert_serial"
	WxpayDirectPrivateKeyOptionKey  = "payment_setting.wxpay_direct_private_key"
	WxpayDirectPublicKeyOptionKey   = "payment_setting.wxpay_direct_public_key"
	WxpayDirectPublicKeyIdOptionKey = "payment_setting.wxpay_direct_public_key_id"
	WxpayDirectMinTopUpOptionKey    = "payment_setting.wxpay_direct_min_topup"
)

// 默认配置
var paymentSetting = PaymentSetting{
	AmountOptions:  []int{10, 20, 50, 100, 200, 500},
	AmountDiscount: map[int]float64{},
	// 没有保存过签名方式的站点按 MD5 运行，升级后行为不变。
	EpaySignType: EpaySignTypeMD5,
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("payment_setting", &paymentSetting)
}

func GetPaymentSetting() *PaymentSetting {
	return &paymentSetting
}

func IsPaymentComplianceConfirmed() bool {
	return paymentSetting.ComplianceConfirmed &&
		paymentSetting.ComplianceTermsVersion == CurrentComplianceTermsVersion
}

// formatPemKey wraps a bare base64 key body into a PEM block, leaving values
// that already carry PEM headers untouched.
func formatPemKey(key string, blockType string) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" || strings.HasPrefix(trimmed, "-----BEGIN") {
		return trimmed
	}
	var builder strings.Builder
	builder.WriteString("-----BEGIN ")
	builder.WriteString(blockType)
	builder.WriteString("-----\n")
	builder.WriteString(trimmed)
	builder.WriteString("\n-----END ")
	builder.WriteString(blockType)
	builder.WriteString("-----")
	return builder.String()
}

// ParseWxpayDirectPrivateKey mirrors the runtime wechatpay-go key loading, so
// saved settings are validated with the same parser that handles callbacks.
func ParseWxpayDirectPrivateKey(key string) (*rsa.PrivateKey, error) {
	return utils.LoadPrivateKey(formatPemKey(key, "PRIVATE KEY"))
}

// ParseWxpayDirectPublicKey mirrors the runtime wechatpay-go key loading and
// returns the parsed RSA public key.
func ParseWxpayDirectPublicKey(key string) (*rsa.PublicKey, error) {
	return utils.LoadPublicKey(formatPemKey(key, "PUBLIC KEY"))
}

// ValidateEpaySignOption checks a change to the Epay signing settings against
// the saved ones. While RSA is active, both keys must parse; under MD5 only a
// newly entered key is checked.
func ValidateEpaySignOption(key, value string) error {
	if key != EpaySignTypeOptionKey && key != EpayMerchantPrivateKeyOptionKey && key != EpayPlatformPublicKeyOptionKey {
		return nil
	}
	// Saved values are written under OptionMapRWMutex by the option update path.
	common.OptionMapRWMutex.RLock()
	signType := paymentSetting.EpaySignType
	privateKey := paymentSetting.EpayMerchantPrivateKey
	publicKey := paymentSetting.EpayPlatformPublicKey
	common.OptionMapRWMutex.RUnlock()
	switch key {
	case EpaySignTypeOptionKey:
		if value != EpaySignTypeMD5 && value != EpaySignTypeRSA {
			return common.NewMessage("Epay signature type must be MD5 or RSA")
		}
		signType = value
	case EpayMerchantPrivateKeyOptionKey:
		privateKey = value
	case EpayPlatformPublicKeyOptionKey:
		publicKey = value
	}
	rsaActive := signType == EpaySignTypeRSA
	if rsaActive || (key == EpayMerchantPrivateKeyOptionKey && strings.TrimSpace(value) != "") {
		if _, err := epay.ParseRSAPrivateKey(privateKey); err != nil {
			return common.NewMessage("The Epay merchant private key is missing or invalid")
		}
	}
	if rsaActive || (key == EpayPlatformPublicKeyOptionKey && strings.TrimSpace(value) != "") {
		if _, err := epay.ParseRSAPublicKey(publicKey); err != nil {
			return common.NewMessage("The Epay platform public key is missing or invalid")
		}
	}
	return nil
}

// ValidateAlipayDirectOption checks an Alipay direct-pay settings change
// against the saved ones. Enabling the channel requires the full credential
// set to be present and parseable; while disabled, only the key piece being
// saved is parsed so the settings UI can save credentials piece by piece.
func ValidateAlipayDirectOption(key, value string) error {
	if key != AlipayDirectEnabledOptionKey && key != AlipayDirectAppIdOptionKey && key != AlipayDirectPrivateKeyOptionKey && key != AlipayDirectAlipayPublicKeyOptionKey {
		return nil
	}
	common.OptionMapRWMutex.RLock()
	enabled := paymentSetting.AlipayDirectEnabled
	appId := paymentSetting.AlipayDirectAppId
	privateKey := paymentSetting.AlipayDirectPrivateKey
	publicKey := paymentSetting.AlipayDirectAlipayPublicKey
	common.OptionMapRWMutex.RUnlock()
	switch key {
	case AlipayDirectEnabledOptionKey:
		enabled = value == "true"
	case AlipayDirectAppIdOptionKey:
		appId = value
	case AlipayDirectPrivateKeyOptionKey:
		privateKey = value
	case AlipayDirectAlipayPublicKeyOptionKey:
		publicKey = value
	}
	if enabled {
		if strings.TrimSpace(appId) == "" || strings.TrimSpace(privateKey) == "" {
			return common.NewMessage("The Alipay direct-pay app id and merchant private key are required")
		}
		client, err := alipay.New(appId, privateKey, false)
		if err != nil {
			return common.NewMessage("The Alipay direct-pay merchant private key is missing or invalid")
		}
		if strings.TrimSpace(publicKey) == "" {
			return common.NewMessage("The Alipay direct-pay public key is required")
		}
		if err = client.LoadAliPayPublicKey(publicKey); err != nil {
			return common.NewMessage("The Alipay direct-pay public key is missing or invalid")
		}
		return nil
	}
	if key == AlipayDirectPrivateKeyOptionKey && strings.TrimSpace(value) != "" {
		if _, err := ParseAlipayDirectPrivateKey(value); err != nil {
			return common.NewMessage("The Alipay direct-pay merchant private key is missing or invalid")
		}
	}
	if key == AlipayDirectAlipayPublicKeyOptionKey && strings.TrimSpace(value) != "" {
		if _, err := ParseAlipayDirectPublicKey(value); err != nil {
			return common.NewMessage("The Alipay direct-pay public key is missing or invalid")
		}
	}
	return nil
}

// ParseAlipayDirectPrivateKey mirrors the runtime smartwalle/alipay private
// key loading (PKCS1 then PKCS8), so saved settings are validated with the
// same parser that signs orders.
func ParseAlipayDirectPrivateKey(key string) (*rsa.PrivateKey, error) {
	if privateKey, err := ncrypto.DecodePrivateKey([]byte(key)).PKCS1().RSAPrivateKey(); err == nil {
		return privateKey, nil
	}
	return ncrypto.DecodePrivateKey([]byte(key)).PKCS8().RSAPrivateKey()
}

// ParseAlipayDirectPublicKey mirrors the runtime smartwalle/alipay public key
// loading (PKIX RSA).
func ParseAlipayDirectPublicKey(key string) (*rsa.PublicKey, error) {
	return ncrypto.DecodePublicKey([]byte(key)).PKIX().RSAPublicKey()
}

// ValidateWxpayDirectOption checks a Wxpay direct-pay settings change against
// the saved ones. Enabling the channel requires the full merchant public-key
// credential set to be present and parseable; while disabled, only the key
// piece being saved is parsed so the settings UI can save credentials piece
// by piece.
func ValidateWxpayDirectOption(key, value string) error {
	if key != WxpayDirectEnabledOptionKey && key != WxpayDirectAppIdOptionKey && key != WxpayDirectMchIdOptionKey && key != WxpayDirectApiV3KeyOptionKey &&
		key != WxpayDirectCertSerialOptionKey && key != WxpayDirectPrivateKeyOptionKey && key != WxpayDirectPublicKeyOptionKey &&
		key != WxpayDirectPublicKeyIdOptionKey {
		return nil
	}
	common.OptionMapRWMutex.RLock()
	enabled := paymentSetting.WxpayDirectEnabled
	appId := paymentSetting.WxpayDirectAppId
	mchId := paymentSetting.WxpayDirectMchId
	apiV3Key := paymentSetting.WxpayDirectApiV3Key
	certSerial := paymentSetting.WxpayDirectCertSerial
	privateKey := paymentSetting.WxpayDirectPrivateKey
	publicKey := paymentSetting.WxpayDirectPublicKey
	publicKeyId := paymentSetting.WxpayDirectPublicKeyId
	common.OptionMapRWMutex.RUnlock()
	switch key {
	case WxpayDirectEnabledOptionKey:
		enabled = value == "true"
	case WxpayDirectAppIdOptionKey:
		appId = value
	case WxpayDirectMchIdOptionKey:
		mchId = value
	case WxpayDirectApiV3KeyOptionKey:
		apiV3Key = value
	case WxpayDirectCertSerialOptionKey:
		certSerial = value
	case WxpayDirectPrivateKeyOptionKey:
		privateKey = value
	case WxpayDirectPublicKeyOptionKey:
		publicKey = value
	case WxpayDirectPublicKeyIdOptionKey:
		publicKeyId = value
	}
	if enabled {
		for _, field := range []struct{ label, value string }{
			{"app id", appId}, {"mch id", mchId}, {"api v3 key", apiV3Key}, {"cert serial", certSerial},
			{"private key", privateKey}, {"public key", publicKey}, {"public key id", publicKeyId},
		} {
			if strings.TrimSpace(field.value) == "" {
				return common.NewMessage("The Wxpay direct-pay " + field.label + " is required")
			}
		}
		if _, err := ParseWxpayDirectPrivateKey(privateKey); err != nil {
			return common.NewMessage("The Wxpay direct-pay merchant private key is missing or invalid")
		}
		if _, err := ParseWxpayDirectPublicKey(publicKey); err != nil {
			return common.NewMessage("The Wxpay direct-pay public key is missing or invalid")
		}
		return nil
	}
	if key == WxpayDirectPrivateKeyOptionKey && strings.TrimSpace(value) != "" {
		if _, err := ParseWxpayDirectPrivateKey(value); err != nil {
			return common.NewMessage("The Wxpay direct-pay merchant private key is missing or invalid")
		}
	}
	if key == WxpayDirectPublicKeyOptionKey && strings.TrimSpace(value) != "" {
		if _, err := ParseWxpayDirectPublicKey(value); err != nil {
			return common.NewMessage("The Wxpay direct-pay public key is missing or invalid")
		}
	}
	return nil
}
