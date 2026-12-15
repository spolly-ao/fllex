package payment

import (
	"context"
	"errors"
	"time"

	"github.com/spolly-ao/fllex/money"
)

// ErrSplitRefused: o gateway (ou a validação antes dele) recusou a repartição
// da cobrança, e a cobrança não chegou a começar. Quem chama pode cobrar outra
// vez sem repartição: nada foi pedido ao cliente. Uma falha de rede ou um
// tempo esgotado nunca vêm com este erro, porque aí não se sabe se a cobrança
// começou.
var ErrSplitRefused = errors.New("fllex: o gateway recusou a repartição da cobrança")

// Split é a repartição de uma cobrança no próprio gateway: do líquido (o bruto
// menos a comissão do gateway), Keep fica com quem cobra e o resto segue logo
// para a conta bancária de um terceiro.
type Split struct {
	// IBAN é a conta do beneficiário.
	IBAN string
	// Keep é o valor fixo que fica com quem cobra, na moeda da cobrança.
	Keep money.Amount
	// BeneficiaryName e BeneficiaryTaxID identificam o beneficiário na
	// factura que o gateway emite pela parte de quem cobra.
	BeneficiaryName  string
	BeneficiaryTaxID string
	// Description é o texto das transferências e da linha da factura.
	Description string
}

// SplitState é o estado da transferência da parte do beneficiário.
type SplitState string

const (
	SplitPending    SplitState = "pending"
	SplitProcessing SplitState = "processing"
	SplitCompleted  SplitState = "completed"
	SplitPartial    SplitState = "partial"
	SplitFailed     SplitState = "failed"
)

// Final diz se o estado já não muda: a transferência acabou, por inteiro, em
// parte ou falhada.
func (s SplitState) Final() bool {
	return s == SplitCompleted || s == SplitPartial || s == SplitFailed
}

// SplitStatus é o que o gateway diz da repartição de uma cobrança. Os valores
// são os do gateway; um que ele não mandou fica a zero na moeda da cobrança.
type SplitStatus struct {
	State SplitState
	IBAN  string
	// Gross é o bruto, Fee a comissão do gateway e Net o líquido.
	Gross money.Amount
	Fee   money.Amount
	Net   money.Amount
	// Kept é a parte de quem cobra, e Beneficiary a do terceiro.
	Kept        money.Amount
	Beneficiary money.Amount
	// OrderID é a ordem da transferência no gateway.
	OrderID string
	// Reason explica um estado parcial ou falhado.
	Reason string
	// InvoiceNumber e InvoiceURL são a factura da parte de quem cobra.
	InvoiceNumber string
	InvoiceURL    string
	// Date é quando o gateway registou a repartição, se o disse.
	Date *time.Time
}

// SplitCharger é a capacidade de cobrar com repartição no gateway.
//
// Devolve [ErrSplitRefused] (embrulhado) quando a repartição foi recusada sem
// a cobrança começar. O resultado traz [ChargeResult.Split] quando o gateway
// já respondeu com o estado da repartição.
type SplitCharger interface {
	ChargeSplit(ctx context.Context, req ChargeRequest, split Split) (ChargeResult, error)
}
