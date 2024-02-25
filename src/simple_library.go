// Simple Library
// A software system for organizing your personal library.
// Written by Ashley Theiss (@beforeyouknowit) - Feb-Mar 2024.

/* --------------------------- */

package main

/* --------------------------- */

import (
	// Standard Go library packages
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"

	// Import the Gorilla WebSocket library
	"github.com/gorilla/websocket"

	// Import the Kivik ORM
	// Import Kivik's CoucbDB v3 driver
	_ "github.com/go-kivik/couchdb/v3"
	// Import @gregdel's Pushover API connector
	// "https://github.com/gregdel/pushover"
)

/* --------------------------------------------------------------------------------- */

// Define structs to correspond with the JSON schemas for the various objects stored in our CouchDB/PouchDB database(s).
// Data family structure note: Covers belong to Books, Books belong to Containers, and Containers belong to Shelves.
// Shelves do not yet belong to furniture, (i.e. a specific book case or library aisle,) and have not been implemented yet.

type Book struct {
	ASIN             []string `json:"asin"`              // book's Amazon serial number
	ASINStore        []string `json:"asin_store"`        // book's Amazon ASIN store, e.g. Amazon US, CA, UK, AU, DE, etc.
	Authors          []string `json:"authors"`           // book's author(s)
	BookUUID         []string `json:"book_id"`           // book's unique ID in our database, as sometimes in the wild there are multiple editions per ISBN13 etc
	Edition          []string `json:"book_edition"`      // book's print edition
	CreatedOn        uint64   `json:"created_on"`        // book's creation timestamp in app
	IsCheckedIn      bool     `json:"is_checked_in"`     // boolean for current checkin status
	IsMissing        bool     `json:"is_missing"`        // boolean for marking a book as missing from library, should default to false
	ISBN13           uint64   `json:"isbn13"`            // book's ISBN13
	Language         []string `json:"language"`          // book's language, i.e. via ISO 639
	LastLocation     []string `json:"last_location"`     // last known ContainerID
	LastModified     []string `json:"last_modified"`     // book's last record modification timestamp in our database
	LastSeen         uint64   `json:"last_seen"`         // timestamp
	Pages            uint16   `json:"pages"`             // book's total number of published pages
	Publisher        []string `json:"publisher"`         // book's publisher
	PublisherCountry []string `json:"publisher_country"` // book's publisher's country of release, via ISO 3166-1 2-letter country codes
	SpineDepth       float32  `json:"spine_depth"`       // in centimeters, at thickest/deepest part of the closed book
	SpineLength      float32  `json:"spine_length"`      // in centimeters, at tallest/longest part of the closed book
	SpineWidth       float32  `json:"spine_width"`       // in centimeters, at widest part of the closed book
	Title            []string `json:"title"`             // book's title
}

type Container struct {
	BelongsToShelf     uint64   `json:"belongs_to_shelf"`     // container belongs to a unique ShelfUUID
	ContainerUUID      []string `json:"container_id"`         // container's UUID
	CreatedOn          uint64   `json:"created_on"`           // container's creation timestamp in app
	Description        []string `json:"description"`          // for custom descriptions
	Depth              float32  `json:"depth"`                // container's depth in centimeters
	Height             float32  `json:"height"`               // container's height in centimeters
	Ignored            bool     `json:"ignored"`              // container's ignored state, usually false, only true if the container is "skipped" in an array of shelves and containers
	LEDPixelController uint64   `json:"led_pixel_controller"` // container's LEDs are controlled/mapped to this LED controller
	LEDPixelCount      uint64   `json:"led_pixel_count"`      // container's pixel count, in addressable pixels/channels
	LEDPixelLayout     []string `json:"led_pixel_layout"`     // container's pixel layout, noted as "vertical-toptobottom" or "horizontal-lefttoright" or "diagonal-toplefttobottomright" etc.
	LEDPixelMap        []string `json:"led_pixel_map"`        // conatiner's LED pixel map, i.e. the start and end pixel numbers for this container
	Width              float32  `json:"width"`                // conatiner's width in centimeters
}

type Cover struct {
	BookUUID     []string `json:"book_id"`       // cover belongs to this book UUID
	CreatedOn    uint64   `json:"created_on"`    // cover's creation timestamp in app
	LastModified uint64   `json:"last_modified"` // cover's last modification timestamp
	SourcedFrom  []string `json:"source"`        // cover's media's source location, e.g. from an API, from user photo or scan, etc.
	URL          []string `json:"cover_url"`     // cover's URL
}

type Database struct {
	CreatedOn    uint64   `json:"created_on"`             // database connection's record creation timestamp
	LastModified uint64   `json:"last_modified"`          // database connection's record last modified timestamp
	Type         []string `json:"database_type"`          // database connection's type, i.e. CouchDB, PouchDB etc.
	PasswordHash []string `json:"database_password_hash"` // database connection's hashed password
	URL          []string `json:"database_url"`           // database connection's URL
	User         []string `json:"database_user"`          // database connection's user account
}

type LEDController struct {
	AvahiName      []string `json:"avahi_name"`        // LED controller's Avahi / MDNS name on LAN, i.e. "simple-library-cab3425.local"
	ConnectionType []string `json:"connection_type"`   // LED controller's connection type, i.g. "WebSockets"
	ControllerUUID []string `json:"led_controller_id"` // LED controller's UUID
}

type SystemLog struct {
	Notes     []string `json:"notes"`     // log's notes
	Timestamp uint64   `json:"timestamp"` // log's timestamp
	Type      []string `json:"type"`      // log's type, i.e. Alert, Container, Cover, Database, LEDController, LEDMapping, Shelf, Status, User
}

type Shelf struct {
	Description        []string `json:"description"`          // shelf's custom description if set, otherwise, usually an empty string
	Depth              float32  `json:"depth"`                // shelf depth in centimeters
	Height             float32  `json:"height"`               // shelf height in centimeters
	Ignored            bool     `json:"ignored"`              // shelf's ignored state, usually false, only true if shelf is "skipped" in an array of shelves and containers
	LEDPixelController uint64   `json:"led_pixel_controller"` // shelf's LED pixel controller
	ShelfUUID          []string `json:"shelf_id"`             // shelf's UUID
	Name               []string `json:"shelf_name"`           // shelf's name, e.g. "A-3" for the first column (A), and the 3rd row from the top, etc.
	Width              float32  `json:"width"`                // shelf width in centimeters
}

type BookTransaction struct {
	BookUUID        []string `json:"book_id"`     // the book a library transaction is being performed on
	Description     []string `json:"description"` // transaction's description, as "checkin" or "checkout" etc.
	Timestamp       uint64   `json:"timestamp"`   // transaction's timestamp
	Timezone        []string `json:"time_zone"`   // transaction's timezone in RFC3339 notation, i.e. "-0800 PST"
	TransactionUUID []string `json:"transaction"` // transaction's UUID
	Type            []string `json:"type"`        // transaction's type, i.e. Checkin, Checkout, Delete, Missing, Move, New, Update
	User            []string `json:"user"`        // transaction initiated by user
}

type User struct {
	CreatedOn       uint64   `json:"created_on"`       // user's creation timestamp
	EmailAddress    []string `json:"email_address"`    // user's email address
	FirstName       []string `json:"first_name"`       // user's first name
	LastName        []string `json:"last_name"`        // user's last name
	LastSeen        uint64   `json:"last_seen"`        // uer's last activity seen by app
	MoodLightHex    []string `json:"moodlight_hex"`    // user's preferred mood light in RGB hex code, i.e. #FF00FF
	PermissionLevel uint16   `json:"permission_level"` // user's permission level to administer the app, higher integers have less permission
	Timezone        []string `json:"time_zone"`        // user's timezone in RFC3339 notation, i.e. "-0800 PST"
	Username        []string `json:"username"`         // user's username
	UserUUID        []string `json:"user_id"`          // user's UUID
}

/* --------------------------------------------------------------------------------- */

// Set application service address & port details
var addr = flag.String("addr", "localhost:8080", "http service address")
var upgrader = websocket.Upgrader{} // use default options

// Define 'echo' function for http.HandleFunc
func echo(writer http.ResponseWriter, reader *http.Request) {
	connection, err := upgrader.Upgrade(writer, reader, nil)
	if err != nil {
		log.Print("upgrade:", err)
		return
	}
	defer connection.Close()
	for {
		mt, message, err := connection.ReadMessage()
		if err != nil {
			log.Println("Websocket read error: ", err)
			break
		}
		log.Printf("Websocket recieved: %s", message)
		err = connection.WriteMessage(mt, message)
		if err != nil {
			log.Println("Websocket write error: ", err)
			break
		}
	}
}

func home(writer http.ResponseWriter, reader *http.Request) {
	homeTemplate.Execute(writer, "ws://"+reader.Host+"/echo")
}

/* --------------------------------------------------------------------------------- */

func main() {
	fmt.Println("Welcome to Simple Library.")
	fmt.Println("Looking for environment variables and configuration...")

	fmt.Println("Attempting to connect to localhost CouchDB database...")

	// client, _ := kivik.New("simple_library", "http://localhost:5984/")
	// err := client.Authenticate(ctx, couchdb.BasicAuth("simplelibrary", "simplelibrary"))

	flag.Parse()
	log.SetFlags(0)
	http.HandleFunc("/echo", echo)
	http.HandleFunc("/", home)
	log.Fatal(http.ListenAndServe(*addr, nil))
}

/* --------------------------------------------------------------------------------- */

var homeTemplate = template.Must(template.New("").Parse(`
<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8">
<script type = "text/javascript">  
	window.addEventListener("load", function(evt) {

			var output = document.getElementById("output");
			var input = document.getElementById("input");
			var ws;

			var print = function(message) {
					var d = document.createElement("div");
					d.textContent = message;
					output.appendChild(d);
					output.scroll(0, output.scrollHeight);
			};

			document.getElementById("open").onclick = function(evt) {
					if (ws) {
							return false;
					}
					ws = new WebSocket("{{.}}");
					ws.onopen = function(evt) {
							print("OPEN");
					}
					ws.onclose = function(evt) {
							print("CLOSE");
							ws = null;
					}
					ws.onmessage = function(evt) {
							print("RESPONSE: " + evt.data);
					}
					ws.onerror = function(evt) {
							print("ERROR: " + evt.data);
					}
					return false;
			};

			document.getElementById("send").onclick = function(evt) {
					if (!ws) {
							return false;
					}
					print("SEND: " + input.value);
					ws.send(input.value);
					return false;
			};

			document.getElementById("close").onclick = function(evt) {
					if (!ws) {
							return false;
					}
					ws.close();
					return false;
			};

	});
</script>
</head>
<body>
	<table>
		<tr>
			<td valign="top" width="50%">
				<p>Click "Open" to create a connection to the server, 
				"Send" to send a message to the server and "Close" to close the connection. You can change the message and send multiple times.</p>
				<form>
					<button id="open">Open</button>
					<button id="close">Close</button>
					<p>
						<input id="input" type="text" value="Hello world!">
					</p>
					<button id="send">Send</button>
				</form>
			</td>
			<td valign="top" width="50%">
				<div id="output" style="max-height: 70vh;overflow-y: scroll;"></div>
			</td>
		</tr>
	</table>
</body>
</html>
`))

/* --------------------------------------------------------------------------------- */
