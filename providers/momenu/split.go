package momenu

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/spolly-ao/fllex/money"
	"github.com/spolly-ao/fllex/payment"
)

// Os mínimos da repartição, em kwanzas: cada parte com pelo menos
// MinimoParteKZ, e a cobrança inteira com pelo menos [MinimoKZ].
const MinimoParteKZ = 50

// ibanAngolano é a forma que o MoMenu aceita: AO e 23 algarismos.
var ibanAngolano = regexp.MustCompile(`^AO\d{23}$`)

// Os códigos com que o MoMenu recusa uma repartição antes de cobrar. Com
// qualquer deles nada foi pedido ao cliente, e a cobrança pode repetir-se sem
// repartição.
var codigosDaReparticao = []string{
	"SPLIT_",
	"BANK_ACCOUNT_NOT_VERIFIED",
	"INSTANT_WITHDRAW_REQUIRED",
	"FE_CONFIG_REQUIRED",
}

// ChargeSplit cobra com repartição: do líquido, split.Keep fica na conta de
// quem cobra e o resto segue logo para o IBAN do beneficiário.
//
// A repartição confere-se aqui antes de ir à rede (o IBAN, os mínimos de cada
// parte, o nome, o NIF e a descrição), e uma recusa dela, aqui ou no MoMenu,
// vem com [payment.ErrSplitRefused]: a cobrança não começou, e pode pedir-se
// outra vez sem repartição. O resto dos erros é o de [Provider.Charge].
func (p *Provider) ChargeSplit(ctx context.Context, req payment.ChargeRequest, split payment.Split) (payment.ChargeResult, error) {
	if !p.Configured() {
		return payment.ChargeResult{}, payment.ErrNotConfigured
	}
	if !p.SupportsCurrency(req.Amount.Currency) {
		return payment.ChargeResult{}, payment.ErrUnsupportedCurrency
	}
	if !req.Amount.IsPositive() {
		return payment.ChargeResult{}, payment.ErrAmountNotPositive
	}
	campos, err := camposDaReparticao(req.Amount, split)
	if err != nil {
		return payment.ChargeResult{}, err
	}
	res, err := p.cobrar(ctx, req, campos)
	if err != nil && recusaDaReparticao(err) {
		return payment.ChargeResult{}, fmt.Errorf("%w: %w", payment.ErrSplitRefused, err)
	}
	return res, err
}

// camposDaReparticao confere a repartição e devolve os campos do pedido.
func camposDaReparticao(total money.Amount, s payment.Split) (*SplitFields, error) {
	recusar := func(motivo string) error {
		return fmt.Errorf("momenu: repartição: %s: %w", motivo, payment.ErrSplitRefused)
	}
	iban := strings.ToUpper(strings.Join(strings.Fields(s.IBAN), ""))
	if !ibanAngolano.MatchString(iban) {
		return nil, recusar("o IBAN não é angolano (AO e 23 algarismos)")
	}
	if money.NormalizeCurrency(string(s.Keep.Currency)) != money.AOA {
		return nil, recusar("a parte de quem cobra não está em kwanzas")
	}
	// O MoMenu trabalha em kwanzas inteiros, e um valor com cêntimos seria
	// arredondado por ele sem dizer para que lado.
	if s.Keep.Minor%100 != 0 {
		return nil, recusar("a parte de quem cobra não é em kwanzas inteiros")
	}
	if s.Keep.Major() < MinimoParteKZ {
		return nil, recusar(fmt.Sprintf("a parte de quem cobra fica abaixo de %d Kz", MinimoParteKZ))
	}
	if total.Major() < MinimoKZ {
		return nil, recusar(fmt.Sprintf("a cobrança fica abaixo de %d Kz", MinimoKZ))
	}
	// A parte do beneficiário é o líquido menos Keep. A comissão do gateway
	// não se sabe aqui ao cêntimo, mas o bruto menos Keep é um teto dela: se
	// esse já não chega ao mínimo, o gateway recusa de certeza.
	if total.Major()-s.Keep.Major() < MinimoParteKZ {
		return nil, recusar(fmt.Sprintf("a parte do beneficiário fica abaixo de %d Kz", MinimoParteKZ))
	}
	nome := strings.TrimSpace(s.BeneficiaryName)
	if nome == "" {
		return nil, recusar("falta o nome do beneficiário")
	}
	nif := strings.TrimSpace(s.BeneficiaryTaxID)
	if len(nif) < 9 || len(nif) > 14 {
		return nil, recusar("o NIF do beneficiário tem de ter entre 9 e 14 carateres")
	}
	descricao := strings.TrimSpace(s.Description)
	if descricao == "" {
		return nil, recusar("falta a descrição")
	}
	return &SplitFields{
		Split:           true,
		IBAN:            iban,
		IsPercent:       false,
		Value:           float64(s.Keep.Major()),
		BeneficiaryName: nome,
		BeneficiaryNif:  nif,
		Description:     descricao,
	}, nil
}

// recusaDaReparticao diz se o erro é o MoMenu a recusar a repartição antes de
// cobrar. Uma resposta 5xx nunca é: aí não se sabe se a cobrança começou.
func recusaDaReparticao(err error) bool {
	var ge *payment.GatewayError
	if errors.As(err, &ge) {
		if ge.StatusCode < 400 || ge.StatusCode >= 500 {
			return false
		}
		return temCodigoDaReparticao(ge.Code + " " + ge.Message + " " + ge.Body)
	}
	// A recusa com sucesso a falso chega como texto (ver recusa).
	return temCodigoDaReparticao(err.Error())
}

func temCodigoDaReparticao(texto string) bool {
	t := strings.ToUpper(texto)
	for _, c := range codigosDaReparticao {
		if strings.Contains(t, c) {
			return true
		}
	}
	return false
}

// splitDe traduz a repartição do MoMenu. Um estado que não se conhece fica
// pendente: nunca se dá por acabada uma transferência que não se percebeu.
func splitDe(s *SplitInfo) *payment.SplitStatus {
	if s == nil {
		return nil
	}
	kz := func(v float64) money.Amount { return money.FromFloat(v, money.AOA) }
	out := &payment.SplitStatus{
		State:         payment.SplitPending,
		IBAN:          s.IBAN,
		Gross:         kz(s.GrossAmount),
		Fee:           kz(s.FeeAmount),
		Net:           kz(s.NetAmount),
		Kept:          kz(s.PlatformAmount),
		Beneficiary:   kz(s.BeneficiaryAmount),
		OrderID:       s.OrderID,
		Reason:        s.Reason,
		InvoiceNumber: s.PlatformInvoiceNumber,
		InvoiceURL:    s.PlatformInvoiceURL,
	}
	switch e := payment.SplitState(strings.ToLower(strings.TrimSpace(s.Status))); e {
	case payment.SplitProcessing, payment.SplitCompleted, payment.SplitPartial, payment.SplitFailed:
		out.State = e
	}
	if t, ok := parseDate(s.Date); ok {
		out.Date = &t
	}
	return out
}

// Garante, na compilação, que o provider tem a capacidade.
var _ payment.SplitCharger = (*Provider)(nil)
