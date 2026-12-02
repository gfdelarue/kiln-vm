package models

type VMMemory struct {
	MaximumMB   int  `json:"maximum_mb"`
	TargetMB    int  `json:"target_mb"`
	ActualMB    int  `json:"actual_mb"`
	AvailableMB *int `json:"available_mb,omitempty"`
}

type UpdateVMMemoryRequest struct {
	MaximumMB *int `json:"maximum_mb,omitempty"`
	TargetMB  *int `json:"target_mb,omitempty"`
}
