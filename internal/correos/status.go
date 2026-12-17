package correos

import "strings"

// Status is the canonical, carrier-agnostic parcel lifecycle state.
type Status string

const (
	StatusRegistered     Status = "registered"
	StatusInTransit      Status = "in_transit"
	StatusOutForDelivery Status = "out_for_delivery"
	StatusAtPickupPoint  Status = "at_pickup_point"
	StatusDelivered      Status = "delivered"
	StatusReturning      Status = "returning"
	StatusProblem        Status = "problem"
	StatusUnknown        Status = "unknown"
)

// Carrier identifies whether an envelope belongs to Correos or Correos Express.
type Carrier string

const (
	CarrierCorreos        Carrier = "correos"
	CarrierCorreosExpress Carrier = "correos_express"
)

// statusMap holds confirmed Correos and Correos Express codEvento mappings.
// Unmapped codes intentionally resolve to StatusUnknown rather than guessing.
var statusMap = map[string]Status{
	// Correos standard event codes.
	"A010000V": StatusRegistered,     // Admitido
	"A090000V": StatusRegistered,     // Pre-registrado / admitido
	"P040000V": StatusInTransit,      // Clasificado
	"P090000V": StatusInTransit,      // Transferido a proveedor externo
	"P100000V": StatusInTransit,      // Clasificado
	"P101110V": StatusInTransit,      // En tránsito (origen)
	"P101120V": StatusInTransit,      // En tránsito (hacia unidad de reparto)
	"P110000V": StatusInTransit,      // Clasificado
	"G01L010V": StatusInTransit,      // En unidad de reparto
	"H01I360V": StatusInTransit,      // Entrega concertada
	"H020000V": StatusOutForDelivery, // En reparto
	"L010000V": StatusAtPickupPoint,  // En oficina / Lista de Correos
	"H01I350V": StatusAtPickupPoint,  // A disposición del destinatario
	"I010000V": StatusDelivered,      // Entregado
	"I01H210V": StatusDelivered,      // Entregado
	"H010930R": StatusProblem,        // Realizado intento de entrega
	"H01R390V": StatusProblem,        // Intento de entrega: destinatario ausente
	"H06P010V": StatusProblem,        // En proceso de entrega (pendiente nuevo intento)
	"M01E020R": StatusProblem,        // Envío a estacionar: dirección incorrecta
	"O140000V": StatusReturning,      // Solicitada devolución

	// Correos Express event codes (X* prefix).
	"X010000V": StatusRegistered,     // Informado
	"X020000V": StatusInTransit,      // En ruta a la localidad de destino
	"X040000V": StatusInTransit,      // En ruta a la localidad de destino
	"X060000V": StatusInTransit,      // En destino
	"X070000V": StatusInTransit,      // En destino
	"X080000V": StatusOutForDelivery, // En reparto
	"X090060R": StatusProblem,        // Estacionado
	"X090100R": StatusProblem,        // Estacionado
	"X110100V": StatusInTransit,      // Nuevo reparto
	"X120000V": StatusDelivered,      // Entregado
	"X130000R": StatusProblem,        // En gestión
	"X380000V": StatusAtPickupPoint,  // Entregado en PUDO
	"X390000V": StatusAtPickupPoint,  // Disponible en PUDO
}

// MapStatus maps a raw Correos/Correos Express codEvento to a canonical Status.
// It returns (StatusUnknown, false) for empty or unrecognised codes.
func MapStatus(code string) (Status, bool) {
	code = strings.TrimSpace(code)
	if code == "" {
		return StatusUnknown, false
	}
	if status, ok := statusMap[code]; ok {
		return status, true
	}
	return StatusUnknown, false
}
