package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

type mockEvent struct {
	CodEvento        string `json:"codEvento"`
	FecEvento        string `json:"fecEvento"`
	HorEvento        string `json:"horEvento"`
	DesTextoResumen  string `json:"desTextoResumen"`
	DesTextoAmpliado string `json:"desTextoAmpliado,omitempty"`
}

type mockError struct {
	CodError string `json:"codError"`
	DesError string `json:"desError"`
}

type mockEnvelope struct {
	CodEnvio   string      `json:"codEnvio"`
	Codired    string      `json:"codired,omitempty"`
	NomCodired string      `json:"nom_codired,omitempty"`
	Largo      string      `json:"largo,omitempty"`
	Ancho      string      `json:"ancho,omitempty"`
	Alto       string      `json:"alto,omitempty"`
	Peso       string      `json:"peso,omitempty"`
	Eventos    []mockEvent `json:"eventos"`
	Error      mockError   `json:"error"`
}

func fixtures() map[string]mockEnvelope {
	return map[string]mockEnvelope{
		"PQDEMO0001ES": {
			CodEnvio: "PQDEMO0001ES",
			Peso:     "1500",
			Largo:    "30",
			Ancho:    "20",
			Alto:     "10",
			Error:    mockError{CodError: "0", DesError: "OK"},
			Eventos: []mockEvent{
				{CodEvento: "A090000V", FecEvento: "14/12/2026", HorEvento: "18:03:58", DesTextoResumen: "Admitido", DesTextoAmpliado: "El envío ha sido admitido en Correos."},
				{CodEvento: "P040000V", FecEvento: "15/12/2026", HorEvento: "06:52:17", DesTextoResumen: "Clasificado", DesTextoAmpliado: "Envío clasificado en Centro Logístico."},
				{CodEvento: "H020000V", FecEvento: "16/12/2026", HorEvento: "08:46:00", DesTextoResumen: "En reparto", DesTextoAmpliado: "El envío está en proceso de entrega."},
				{CodEvento: "I01H210V", FecEvento: "16/12/2026", HorEvento: "13:12:42", DesTextoResumen: "Entregado", DesTextoAmpliado: "Envío entregado al destinatario."},
			},
		},
		"PQDEMO0002ES": {
			CodEnvio:   "PQDEMO0002ES",
			Codired:    "2803794",
			NomCodired: "MADRID SUC 37. LA ELIPA",
			Peso:       "380",
			Largo:      "24",
			Ancho:      "22",
			Alto:       "13",
			Error:      mockError{CodError: "0", DesError: "OK"},
			Eventos: []mockEvent{
				{CodEvento: "A010000V", FecEvento: "14/12/2026", HorEvento: "10:15:00", DesTextoResumen: "Admitido", DesTextoAmpliado: "Envío admitido en oficina de origen."},
				{CodEvento: "P101110V", FecEvento: "15/12/2026", HorEvento: "04:20:00", DesTextoResumen: "En tránsito", DesTextoAmpliado: "Salida del centro logístico de origen."},
				{CodEvento: "H010930R", FecEvento: "16/12/2026", HorEvento: "11:40:00", DesTextoResumen: "Realizado intento de entrega", DesTextoAmpliado: "Envío de tamaño superior al buzón."},
				{CodEvento: "H01I350V", FecEvento: "16/12/2026", HorEvento: "14:05:00", DesTextoResumen: "A disposición del destinatario", DesTextoAmpliado: "Disponible para recogida en oficina."},
			},
		},
		"3230001234567890": {
			CodEnvio: "3230001234567890",
			Peso:     "920",
			Error:    mockError{CodError: "0", DesError: "OK"},
			Eventos: []mockEvent{
				{CodEvento: "X010000V", FecEvento: "15/12/2026", HorEvento: "19:10:00", DesTextoResumen: "Informado", DesTextoAmpliado: "Información recibida de remitente."},
				{CodEvento: "X020000V", FecEvento: "16/12/2026", HorEvento: "02:35:00", DesTextoResumen: "En ruta a la localidad de destino", DesTextoAmpliado: "Envío en arrastre hacia delegación de destino."},
				{CodEvento: "X060000V", FecEvento: "17/12/2026", HorEvento: "06:40:00", DesTextoResumen: "En destino", DesTextoAmpliado: "Llegada a delegación de destino."},
				{CodEvento: "X080000V", FecEvento: "17/12/2026", HorEvento: "08:15:00", DesTextoResumen: "En reparto", DesTextoAmpliado: "Envío en vehículo de reparto."},
			},
		},
		"3230009876543210": {
			CodEnvio:   "3230009876543210",
			NomCodired: "PUNTO CITYPAQ BARCELONA EIXAMPLE",
			Error:      mockError{CodError: "0", DesError: "OK"},
			Eventos: []mockEvent{
				{CodEvento: "X010000V", FecEvento: "15/12/2026", HorEvento: "17:00:00", DesTextoResumen: "Informado"},
				{CodEvento: "X390000V", FecEvento: "17/12/2026", HorEvento: "09:45:00", DesTextoResumen: "Disponible en PUDO", DesTextoAmpliado: "Disponible en punto de recogida."},
			},
		},
		"PQDEMO0005ES": {
			CodEnvio: "PQDEMO0005ES",
			Error:    mockError{CodError: "0", DesError: "OK"},
			Eventos: []mockEvent{
				{CodEvento: "Z999999X", FecEvento: "17/12/2026", HorEvento: "10:00:00", DesTextoResumen: "Estado experimental no catalogado"},
			},
		},
	}
}

func newHandler() http.Handler {
	data := fixtures()
	mux := http.NewServeMux()
	mux.HandleFunc("/canonico/eventos_envio_servicio/", func(w http.ResponseWriter, r *http.Request) {
		code := strings.TrimPrefix(r.URL.Path, "/canonico/eventos_envio_servicio/")
		code = strings.ToUpper(strings.TrimSpace(code))

		if code == "PQERROR503ES" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}

		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		w.Header().Set("Access-Control-Allow-Origin", "*")

		env, ok := data[code]
		if !ok {
			env = mockEnvelope{
				CodEnvio: code,
				Eventos:  nil,
				Error:    mockError{CodError: "3", DesError: "Sin Trazabilidad en Minerva."},
			}
		} else if strings.EqualFold(r.URL.Query().Get("indUltEvento"), "S") && len(env.Eventos) > 0 {
			env.Eventos = []mockEvent{env.Eventos[len(env.Eventos)-1]}
		}

		_ = json.NewEncoder(w).Encode([]mockEnvelope{env})
	})
	return mux
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8787", "listen address")
	flag.Parse()

	fmt.Printf("Correos mock server listening on http://%s\n\n", *addr)
	fmt.Println("Sample tracking codes:")
	fmt.Println("  PQDEMO0001ES       Correos delivered (full history, 1500g, 30x20x10 cm)")
	fmt.Println("  PQDEMO0002ES       Correos at pickup office after failed delivery attempt")
	fmt.Println("  3230001234567890   Correos Express out for delivery")
	fmt.Println("  3230009876543210   Correos Express ready at PUDO")
	fmt.Println("  PQDEMO0005ES       Unmapped event code (honest status: unknown)")
	fmt.Println("  PQERROR503ES       Simulated HTTP 503 outage (exit code 1)")
	fmt.Println("  <any other code>   Sin Trazabilidad en Minerva (codError=3, exit code 3)")
	fmt.Printf("\nTry:\n  CORREOS_BASE_URL=http://%s go run ./cmd/correos track PQDEMO0002ES --human\n", *addr)
	fmt.Printf("  CORREOS_BASE_URL=http://%s go run ./cmd/correos track PQDEMO0001ES 3230001234567890 UNKNOWN01\n\n", *addr)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newHandler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
