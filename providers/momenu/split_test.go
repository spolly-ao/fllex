package momenu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/spolly-ao/fllex/money"
	"github.com/spolly-ao/fllex/payment"
)

const ibanDeTeste = "AO06004000000000000000001"

func reparticao() payment.Split {
	return payment.Split{
		IBAN:             "ao06 0040 0000 0000 0000 0000 1",
		Keep:             money.FromMajor(300, money.AOA),
		BeneficiaryName:  " Loja Exemplo ",
		BeneficiaryTaxID: "5000000000",
		Description:      "Venda 1",
	}
}

const respostaDoSplit = `"split":{"iban":"` + ibanDeTeste + `","isPercent":false,"value":300,` +
	`"date":"2026-10-15T10:00:00Z","grossAmount":10000,"feeAmount":200,"netAmount":9800,` +
	`"platformAmount":300,"beneficiaryAmount":9500,"status":"processing","orderId":"ord-1",` +
	`"description":"Venda 1","beneficiaryName":"Loja Exemplo","beneficiaryNif":"5000000000",` +
	`"platformInvoiceNumber":"FR 1/1","platformInvoiceUrl":"https://f/fr1"}`

func TestOMulticaixaExpressComReparticaoMandaOsCamposELeOEstado(t *testing.T) {
	var corpo map[string]any
	p, done := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&corpo)
		fmt.Fprint(w, `{"success":true,"transactionId":"tx-1",`+respostaDoSplit+`}`)
	})
	defer done()

	res, err := p.ChargeSplit(context.Background(), payment.ChargeRequest{
		Amount: money.FromMajor(10000, money.AOA), Method: payment.MethodMCX,
		Customer: payment.Customer{Phone: "921234567"},
	}, reparticao())
	if err != nil {
		t.Fatalf("cobrança falhou: %v", err)
	}
	quer := map[string]any{
		"split": true, "iban": ibanDeTeste, "isPercent": false, "value": float64(300),
		"beneficiaryName": "Loja Exemplo", "beneficiaryNif": "5000000000",
		"description": "Venda 1", "instantWithdraw": true,
	}
	for k, v := range quer {
		if corpo[k] != v {
			t.Errorf("campo %s = %v, queria %v", k, corpo[k], v)
		}
	}
	s := res.Split
	if s == nil {
		t.Fatal("a resposta trazia a repartição e o resultado não")
	}
	if s.State != payment.SplitProcessing || s.State.Final() {
		t.Errorf("estado = %q", s.State)
	}
	if s.Gross.Minor != 1000000 || s.Fee.Minor != 20000 || s.Net.Minor != 980000 ||
		s.Kept.Minor != 30000 || s.Beneficiary.Minor != 950000 {
		t.Errorf("valores = %+v", s)
	}
	if s.OrderID != "ord-1" || s.IBAN != ibanDeTeste || s.InvoiceNumber != "FR 1/1" ||
		s.InvoiceURL != "https://f/fr1" || s.Date == nil {
		t.Errorf("repartição = %+v", s)
	}
}

func TestAReferenciaComReparticaoMandaOsCampos(t *testing.T) {
	var corpo map[string]any
	p, done := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&corpo)
		fmt.Fprint(w, `{"success":true,"transactionId":"tx-2","referenceNumber":"123","entity":"01055",`+
			`"split":{"status":"pending"}}`)
	})
	defer done()

	res, err := p.ChargeSplit(context.Background(), payment.ChargeRequest{
		Amount: money.FromMajor(1000, money.AOA), Method: payment.MethodReference,
	}, reparticao())
	if err != nil {
		t.Fatalf("cobrança falhou: %v", err)
	}
	if corpo["split"] != true || corpo["iban"] != ibanDeTeste {
		t.Errorf("corpo = %v", corpo)
	}
	if res.Split == nil || res.Split.State != payment.SplitPending || res.Split.Date != nil {
		t.Errorf("repartição = %+v", res.Split)
	}
}

func TestSemReparticaoOCorpoNaoLevaOsCampos(t *testing.T) {
	var cru string
	p, done := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		bs, _ := json.Marshal(m)
		cru = string(bs)
		fmt.Fprint(w, `{"success":true,"transactionId":"tx-3"}`)
	})
	defer done()

	res, err := p.Charge(context.Background(), payment.ChargeRequest{
		Amount: money.FromMajor(1000, money.AOA), Method: payment.MethodReference,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, campo := range []string{`"split"`, `"iban"`, `"isPercent"`, `"value"`, `"beneficiaryName"`} {
		if strings.Contains(cru, campo) {
			t.Errorf("o corpo sem repartição leva %s: %s", campo, cru)
		}
	}
	if res.Split != nil {
		t.Errorf("repartição = %+v, queria nenhuma", res.Split)
	}
}

func TestAReparticaoEConferidaAntesDaRede(t *testing.T) {
	chamou := false
	p, done := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		chamou = true
		fmt.Fprint(w, `{"success":true}`)
	})
	defer done()

	casos := map[string]func(s *payment.Split, total *money.Amount){
		"iban estrangeiro":        func(s *payment.Split, _ *money.Amount) { s.IBAN = "PT50000000000000000000000" },
		"iban curto":              func(s *payment.Split, _ *money.Amount) { s.IBAN = "AO0600400000" },
		"parte noutra moeda":      func(s *payment.Split, _ *money.Amount) { s.Keep = money.FromMajor(300, money.USD) },
		"parte com cêntimos":      func(s *payment.Split, _ *money.Amount) { s.Keep = money.New(30050, money.AOA) },
		"parte abaixo do mínimo":  func(s *payment.Split, _ *money.Amount) { s.Keep = money.FromMajor(49, money.AOA) },
		"total abaixo do mínimo":  func(_ *payment.Split, t *money.Amount) { *t = money.FromMajor(99, money.AOA) },
		"beneficiário sem mínimo": func(s *payment.Split, t *money.Amount) { *t = money.FromMajor(340, money.AOA) },
		"sem nome":                func(s *payment.Split, _ *money.Amount) { s.BeneficiaryName = "  " },
		"nif curto":               func(s *payment.Split, _ *money.Amount) { s.BeneficiaryTaxID = "12345678" },
		"nif comprido":            func(s *payment.Split, _ *money.Amount) { s.BeneficiaryTaxID = "123456789012345" },
		"sem descrição":           func(s *payment.Split, _ *money.Amount) { s.Description = "" },
	}
	for nome, mudar := range casos {
		t.Run(nome, func(t *testing.T) {
			s := reparticao()
			total := money.FromMajor(1000, money.AOA)
			mudar(&s, &total)
			_, err := p.ChargeSplit(context.Background(), payment.ChargeRequest{
				Amount: total, Method: payment.MethodReference,
			}, s)
			if !errors.Is(err, payment.ErrSplitRefused) {
				t.Errorf("erro = %v, queria a recusa da repartição", err)
			}
			if payment.IsRetryable(err) {
				t.Error("uma repartição recusada não se repete igual")
			}
		})
	}
	if chamou {
		t.Error("uma repartição inválida chegou à rede")
	}
}

func TestChargeSplitConfereOQueOChargeConfere(t *testing.T) {
	semChave := New(Config{})
	if _, err := semChave.ChargeSplit(context.Background(), payment.ChargeRequest{}, reparticao()); !errors.Is(err, payment.ErrNotConfigured) {
		t.Errorf("sem chave: %v", err)
	}
	p := New(Config{APIKey: "c"})
	if _, err := p.ChargeSplit(context.Background(), payment.ChargeRequest{Amount: money.FromMajor(1000, money.USD)}, reparticao()); !errors.Is(err, payment.ErrUnsupportedCurrency) {
		t.Errorf("dólares: %v", err)
	}
	if _, err := p.ChargeSplit(context.Background(), payment.ChargeRequest{Amount: money.Zero(money.AOA)}, reparticao()); !errors.Is(err, payment.ErrAmountNotPositive) {
		t.Errorf("zero: %v", err)
	}
	if _, err := p.ChargeSplit(context.Background(), payment.ChargeRequest{Amount: money.FromMajor(1000, money.AOA), Method: payment.MethodCard}, reparticao()); !errors.Is(err, payment.ErrUnsupportedMethod) {
		t.Errorf("cartão: %v", err)
	}
}

func TestAsRecusasDoMoMenuViramRecusaDaReparticao(t *testing.T) {
	casos := []struct {
		nome    string
		codigo  int
		corpo   string
		recusou bool
	}{
		{"iban inválido", 400, `{"success":false,"error":"SPLIT_INVALID_IBAN","message":"IBAN inválido"}`, true},
		{"conta por verificar", 403, `{"success":false,"message":"BANK_ACCOUNT_NOT_VERIFIED"}`, true},
		{"código no objeto", 400, `{"error":{"code":"SPLIT_LEG_BELOW_MINIMUM","message":"abaixo"}}`, true},
		{"sem levantamento na hora", 400, `{"message":"INSTANT_WITHDRAW_REQUIRED"}`, true},
		{"recusa com sucesso a falso", 200, `{"success":false,"message":"SPLIT_NOT_SUPPORTED: método"}`, true},
		{"outra recusa", 400, `{"success":false,"message":"INVALID_PARAMETERS"}`, false},
		{"servidor em baixo", 502, `{"message":"SPLIT_ qualquer coisa"}`, false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			p, done := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.codigo)
				fmt.Fprint(w, c.corpo)
			})
			defer done()
			_, err := p.ChargeSplit(context.Background(), payment.ChargeRequest{
				Amount: money.FromMajor(1000, money.AOA), Method: payment.MethodReference,
			}, reparticao())
			if err == nil {
				t.Fatal("queria um erro")
			}
			if errors.Is(err, payment.ErrSplitRefused) != c.recusou {
				t.Errorf("recusa da repartição = %v, queria %v (%v)", !c.recusou, c.recusou, err)
			}
		})
	}
}

func TestAConsultaEOAvisoLeemAReparticao(t *testing.T) {
	p, done := comRelogio(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"success":true,"status":"paid","amount":10000,`+
			`"split":{"status":"partial","netAmount":9800,"beneficiaryAmount":9500,"reason":"limite diário"}}`)
	})
	defer done()

	st, err := p.VerifyCharge(context.Background(), "tx-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if st.Split == nil || st.Split.State != payment.SplitPartial || !st.Split.State.Final() ||
		st.Split.Reason != "limite diário" || st.Split.Beneficiary.Minor != 950000 {
		t.Errorf("repartição da consulta = %+v", st.Split)
	}

	for estado, quer := range map[string]payment.SplitState{
		"completed": payment.SplitCompleted,
		"FAILED":    payment.SplitFailed,
		"estranho":  payment.SplitPending,
	} {
		corpo, h := assina(`{"merchantTransactionId":"tx-1","operationStatus":"1",`+
			`"split":{"status":"`+estado+`","orderId":"ord-9"}}`, fixo)
		ev, err := p.ParseWebhookWithHeaders([]byte(corpo), h)
		if err != nil {
			t.Fatal(err)
		}
		if ev.Split == nil || ev.Split.State != quer || ev.Split.OrderID != "ord-9" {
			t.Errorf("%s: repartição do aviso = %+v", estado, ev.Split)
		}
	}
}

func TestOsEstadosFinaisDaReparticao(t *testing.T) {
	for estado, final := range map[payment.SplitState]bool{
		payment.SplitPending: false, payment.SplitProcessing: false,
		payment.SplitCompleted: true, payment.SplitPartial: true, payment.SplitFailed: true,
	} {
		if estado.Final() != final {
			t.Errorf("%s: final = %v", estado, !final)
		}
	}
}
