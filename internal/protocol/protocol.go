package protocol

type Device struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Printers []string `json:"printers"`
	LastSeen int64    `json:"lastSeen"`
}
type Job struct {
	ID        string `json:"id"`
	DeviceID  string `json:"deviceId"`
	Printer   string `json:"printer"`
	Title     string `json:"title"`
	Sender    string `json:"sender"`
	Copies    int    `json:"copies"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}
type Submission struct {
	Job
	Data []byte `json:"data"`
}
type Result struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}
