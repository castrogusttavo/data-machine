//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

type inventoryService struct{}

func isWindowsService() bool {
	isSvc, err := svc.IsWindowsService()
	if err != nil {
		return false
	}
	return isSvc
}

func runAsService() {
	elog, err := eventlog.Open(serviceName)
	if err != nil {
		return
	}
	defer elog.Close()

	elog.Info(1, fmt.Sprintf("Iniciando serviço %s", serviceName))
	if err := svc.Run(serviceName, &inventoryService{}); err != nil {
		elog.Error(1, fmt.Sprintf("Erro ao executar serviço: %v", err))
	}
}

// Execute implementa a interface svc.Handler
func (s *inventoryService) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (ssec bool, errno uint32) {
	const cmdsAccepted = svc.AcceptStop | svc.AcceptShutdown
	changes <- svc.Status{State: svc.StartPending}

	cfgPath := filepath.Join(exeDir(), "config.json")

	// Coleta inicial
	log.Println("Serviço iniciado — executando coleta inicial...")
	runAgentOnce(cfgPath, false, "")

	changes <- svc.Status{State: svc.Running, Accepts: cmdsAccepted}

	// Coleta periódica a cada 60 minutos
	ticker := time.NewTicker(60 * time.Minute)
	defer ticker.Stop()

loop:
	for {
		select {
		case <-ticker.C:
			log.Println("Executando coleta periódica...")
			runAgentOnce(cfgPath, false, "")
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				changes <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				log.Println("Recebido comando de parada do serviço")
				break loop
			}
		}
	}

	changes <- svc.Status{State: svc.StopPending}
	return
}

// installService registra o executável como Serviço Windows (StartAutomatic).
func installService() error {
	exepath, err := os.Executable()
	if err != nil {
		return err
	}

	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("erro ao conectar ao SCM (execute como Administrador): %v", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(serviceName)
	if err == nil {
		s.Close()
		return fmt.Errorf("serviço %s já existe", serviceName)
	}

	s, err = m.CreateService(serviceName, exepath, mgr.Config{
		DisplayName: serviceDesc,
		StartType:   mgr.StartAutomatic,
	})
	if err != nil {
		return err
	}
	defer s.Close()

	if err := eventlog.InstallAsEventCreate(serviceName, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil {
		s.Delete()
		return fmt.Errorf("SetupEventLogSource() falhou: %v", err)
	}

	return nil
}

// removeService para e remove o Serviço Windows.
func removeService() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("erro ao conectar ao SCM: %v", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("erro ao abrir serviço %s: %v", serviceName, err)
	}
	defer s.Close()

	// Tenta parar antes de remover
	status, err := s.Control(svc.Stop)
	if err == nil {
		timeout := time.Now().Add(10 * time.Second)
		for status.State != svc.Stopped {
			if time.Now().After(timeout) {
				break
			}
			time.Sleep(500 * time.Millisecond)
			status, err = s.Query()
			if err != nil {
				break
			}
		}
	}

	if err := s.Delete(); err != nil {
		return fmt.Errorf("erro ao remover serviço: %v", err)
	}

	return nil
}

// startServiceCmd inicia o Serviço Windows via SCM.
func startServiceCmd() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("erro ao conectar ao SCM (execute como Administrador): %v", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("serviço não encontrado (instale primeiro): %v", err)
	}
	defer s.Close()

	status, err := s.Query()
	if err != nil {
		return fmt.Errorf("erro ao consultar status: %v", err)
	}

	if status.State == svc.Running {
		return fmt.Errorf("serviço já está rodando")
	}

	if err := s.Start(); err != nil {
		return fmt.Errorf("erro ao iniciar serviço: %v", err)
	}

	return nil
}

// stopServiceCmd para o Serviço Windows via SCM.
func stopServiceCmd() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()

	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("não foi possível acessar o serviço: %v", err)
	}
	defer s.Close()

	status, err := s.Control(svc.Stop)
	if err != nil {
		return fmt.Errorf("não foi possível parar o serviço: %v", err)
	}

	timeout := time.Now().Add(10 * time.Second)
	for status.State != svc.Stopped {
		if time.Now().After(timeout) {
			return fmt.Errorf("timeout ao parar o serviço")
		}
		time.Sleep(500 * time.Millisecond)
		status, err = s.Query()
		if err != nil {
			return err
		}
	}

	return nil
}
