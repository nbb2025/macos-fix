package audio

type Output struct {
	Name       string  `json:"name"`
	UID        string  `json:"uid"`
	Transport  string  `json:"transport"`
	SampleRate float64 `json:"sampleRate"`
	Running    bool    `json:"running"`
	Mute       string  `json:"mute"`
}

type Client struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	BundleID string `json:"bundleId"`
	Input    bool   `json:"input"`
	Output   bool   `json:"output"`
}

type AppCheck struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

type Finding struct {
	Title     string `json:"title"`
	Thread    string `json:"thread"`
	Route     string `json:"route"`
	PID       int    `json:"pid"`
	Overloads int    `json:"overloads"`
	FirstAt   string `json:"firstAt"`
	LastAt    string `json:"lastAt"`
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
}

type Action struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
	Kind   string `json:"kind"`
}

type Bucket struct {
	At    string `json:"at"`
	Count int    `json:"count"`
}

type Report struct {
	At               string     `json:"at"`
	Since            string     `json:"since"`
	Output           Output     `json:"output"`
	OutputAvailable  bool       `json:"outputAvailable"`
	ClientsAvailable bool       `json:"clientsAvailable"`
	LogsAvailable    bool       `json:"logsAvailable"`
	Overloads        int        `json:"overloads"`
	Unattributed     int        `json:"unattributed"`
	LastOverload     string     `json:"lastOverload"`
	Clients          []Client   `json:"clients"`
	Apps             []AppCheck `json:"apps"`
	Findings         []Finding  `json:"findings"`
	Timeline         []Bucket   `json:"timeline"`
	Status           string     `json:"status"`
	Title            string     `json:"title"`
	Detail           string     `json:"detail"`
	Action           *Action    `json:"action"`
}

type Result struct {
	Report        Report `json:"report"`
	Status        string `json:"status"`
	Message       string `json:"message"`
	Verified      bool   `json:"verified"`
	Overloads     int    `json:"overloads"`
	WindowSeconds int    `json:"windowSeconds"`
}
