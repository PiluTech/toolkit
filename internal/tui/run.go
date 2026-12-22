package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

// ContextSetter é implementada pelas abas que fazem trabalho assíncrono (verificar apps, ler versões):
// o Run entrega a elas o contexto que ELE cancela ao sair.
type ContextSetter interface{ SetContext(ctx context.Context) }

// ErrUpdateRequested é o que o Run devolve quando o usuário escolheu Atualizar no modal de versão nova: quem
// chama fecha a TUI e roda `toolkit update`.
var ErrUpdateRequested = errors.New("atualização pedida")

// SignalError é o que o Run devolve quando um sinal (SIGTERM, SIGHUP) encerrou a TUI com o apagar das lixeiras em andamento: o
// apagar parou entre os itens, o Run esperou o Execute terminar (até signalWait) e o relatório parcial está em Report, para quem
// chama imprimir depois que a tela fechou. Unfinished: a TUI saiu com o Execute ainda em curso (sem relatório). TimedOut: isso
// aconteceu porque o prazo estourou.
type SignalError struct {
	Signal     os.Signal
	Report     string
	TimedOut   bool
	Unfinished bool
	// NothingDeleted: o apagar nem começou (interrompido ou recusado na preparação).
	NothingDeleted bool
	Lang           diagfmt.Lang
	// Completed: o apagar tinha terminado por inteiro quando o sinal chegou.
	Completed bool
}

// Error só diz o que aconteceu: fala em relatório quando ele existe e foi impresso (SIGHUP não imprime: o terminal se foi) e só
// afirma que o apagar parou entre os itens quando há relatório que prove.
func (e *SignalError) Error() string {
	T := func(pt, en, es string) string { return diagfmt.T(e.Lang, pt, en, es) }
	head := fmt.Sprintf(T("encerrado por %v durante o apagar das lixeiras: ", "closed by %v while emptying the trash folders: ", "cerrado por %v durante el borrado de las papeleras: "), e.Signal)
	reread := T("leia os discos de novo para ver o que ficou", "read the disks again to see what is left", "lea los discos de nuevo para ver lo que quedó")
	switch {
	case e.TimedOut:
		return head + fmt.Sprintf(T("o apagar não terminou em %v; %s", "the deletion did not finish within %v; %s", "el borrado no terminó en %v; %s"), signalWait, reread)
	case e.Unfinished:
		return head + T("saiu antes de o apagar terminar; leia os discos de novo", "quit before the deletion finished; read the disks again", "salió antes de que terminara el borrado; lea los discos de nuevo")
	case e.NothingDeleted:
		return head + T("interrompido antes de apagar: nada foi apagado", "interrupted before deleting: nothing was deleted", "interrumpido antes de borrar: no se borró nada")
	case e.Report == "" || e.Signal == syscall.SIGHUP:
		return head + reread
	case e.Completed:
		return head + T("o apagar já tinha terminado; o relatório mostra o que saiu", "the deletion had already finished; the report shows what was removed", "el borrado ya había terminado; el informe muestra lo que salió")
	}
	return head + T("o apagar parou entre os itens; o relatório parcial mostra o que saiu e o que ficou", "the deletion stopped between items; the partial report shows what was removed and what is left", "el borrado se detuvo entre elementos; el informe parcial muestra lo que salió y lo que quedó")
}

// signalWait é o prazo que o Run espera o apagar terminar depois de um sinal (variável só para os testes).
var signalWait = 10 * time.Second

// Run abre a TUI e devolve quando o usuário sai. Quem chama decide ANTES se há terminal (sem terminal,
// --no-tui ou TERM=dumb, a TUI não abre: ver internal/cli).
//
// Ao sair (q, Ctrl+C ou cancelamento de ctx) o contexto das abas é cancelado: nenhuma verificação de
// app ou consulta de versão continua viva depois que o Run volta.
func Run(ctx context.Context, o Options, tabs ...Tab) error {
	return run(ctx, o, nil, tabs...)
}

// RunAreas é o Run com a raiz de áreas (NewWithAreas): é o que o `toolkit` abre.
func RunAreas(ctx context.Context, o Options, areas ...AreaDef) error {
	return runAreas(ctx, o, nil, areas)
}

func runAreas(ctx context.Context, o Options, popts []tea.ProgramOption, areas []AreaDef) error {
	var tabs []Tab
	for _, a := range areas {
		tabs = append(tabs, a.Tabs...)
	}
	return runBuilt(ctx, o, popts, tabs, func() *Model { return NewWithAreas(o, areas) })
}

func run(ctx context.Context, o Options, popts []tea.ProgramOption, tabs ...Tab) error {
	return runBuilt(ctx, o, popts, tabs, func() *Model { return New(o, tabs...) })
}

func runBuilt(parent context.Context, o Options, popts []tea.ProgramOption, tabs []Tab, build func() *Model) error {
	// O programa NÃO morre com o cancelamento do ctx do chamador: o main cancela o ctx em SIGINT (signal.NotifyContext) e o Bubble
	// Tea voltaria na hora, sem esperar o apagar. O cancelamento do pai vira um sinal SIGINT tratado como os outros (abaixo).
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	defer cancel()
	for _, t := range tabs {
		if cs, ok := t.(ContextSetter); ok {
			cs.SetContext(ctx)
		}
	}
	// Os sinais são NOSSOS: o tratador do Bubble Tea trata SIGTERM como Quit e o Run voltaria sem esperar o apagar (e sem relatório).
	popts = append(popts, tea.WithContext(ctx), tea.WithoutSignalHandler())
	m := build()
	m.SetExec(ctx, o.Planner, o.Runner)
	p := tea.NewProgram(m, popts...)
	if o.Updates != nil {
		go func() { // termina com o ctx (cancelado ao sair): não sobra goroutine
			select {
			case u := <-o.Updates:
				p.Send(UpdateInfoMsg(u))
			case <-ctx.Done():
			}
		}()
	}
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	var got atomic.Value // o primeiro sinal recebido
	var timedOut atomic.Bool
	wait := signalWait // lido antes da goroutine, que pode sobreviver ao Run (os testes trocam a variável)
	go func() {
		var s os.Signal
		select {
		case s = <-sigs:
		case <-parent.Done(): // SIGINT pego pelo main (ou cancelamento externo): mesmo caminho do sinal
			s = syscall.SIGINT
		case <-ctx.Done():
			return
		}
		got.Store(&s)
		p.Send(signalMsg{sig: s}) // sem apagar em curso a raiz sai como sempre; com ele, para entre os itens e espera
		// Daqui até o prazo, qualquer outro sinal (INT, TERM, HUP, em qualquer mistura) e o Ctrl+C digitado (Model.Update) são engolidos: nunca se encerra o processo com a
		// TUI aberta (o terminal ficaria em alt-screen/raw). O prazo é a saída garantida e passa por aqui, que restaura a tela.
		select {
		case <-time.After(wait):
			timedOut.Store(true)
			p.Send(tea.QuitMsg{})
		case <-ctx.Done():
		}
	}()
	_, err := p.Run()
	cancel() // antes de voltar: as chamadas em andamento acordam e terminam
	if m.SignalBusy() {
		running := m.signalRunning() // o prazo pode estourar junto com o fim do apagar: aí vale o fim
		se := &SignalError{Report: m.FinalReport(), TimedOut: running && timedOut.Load(), Unfinished: running}
		se.NothingDeleted, se.Completed, se.Lang = m.signalDetail()
		if s, ok := got.Load().(*os.Signal); ok {
			se.Signal = *s
		}
		return se
	}
	if err == nil && m.UpdateRequested() {
		return ErrUpdateRequested
	}
	return err
}
