// SimpleLibrary
// An app platform for organizing your personal book library.
// Written by Ashley Theiss (@beforeyouknowit) - Feb-Mar 2024.

/* --------------------------- */

package simplelibrary

/* --------------------------- */

import (
	// Standard Go library packages
	"context"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"

	// Import the godotenv library
	"github.com/joho/godotenv"

	// Import the Gorilla WebSocket library
	"github.com/gorilla/websocket"

	// Import DBus and the holoplot/go-avahi library
	"github.com/godbus/dbus/v5"
	"github.com/holoplot/go-avahi"

	// Import the Kivik ORM and CoucbDB v3 driver
	"github.com/go-kivik/couchdb"
	_ "github.com/go-kivik/couchdb/v3"
	kivik "github.com/go-kivik/kivik/v3"
	// Import @gregdel's Pushover API connector
	// "https://github.com/gregdel/pushover"
)

/* --------------------------------------------------------------------------------- */

// HTTP Handling

// Configure our HTTP service address & port details.
var addr = flag.String("addr", "localhost:8080", "http service address")
var upgrader = websocket.Upgrader{} // use default Websocket options.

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

// Respond to websocket echo requests.
func home(writer http.ResponseWriter, reader *http.Request) {
	homeTemplate.Execute(writer, "ws://"+reader.Host+"/echo")
}

/* --------------------------------------------------------------------------------- */

// Main app entrypoint

func main() {
	flag.Parse()
	log.SetFlags(0)

	// Begin logging to console.
	fmt.Println("Welcome to SimpleLibrary.")

	// Look for and parse .env into variables:
	fmt.Println("Looking for .env configurations...")
	var env_err = godotenv.Load("../.env")
	if env_err != nil {
		log.Fatalf("Could not load .env file in parent folder, have you configured it yet?")
	}
	couchdb_host := "http://" + os.Getenv("COUCHDB_HOST") + ":5984/"
	couchdb_user := os.Getenv("COUCHDB_USER")
	couchdb_pass := os.Getenv("COUCHDB_PASS")

	// Connect to DBus for Avahi messaging:
	fmt.Println("Connecting to DBus...")
	dbus_conn, dbus_err := dbus.SystemBus()
	if dbus_err != nil {
		log.Fatalf("DBus cannot connect to system bus: %v", dbus_err)
	}

	// Setup Avahi for LAN connections to LED controllers.
	server, mdns_err := avahi.ServerNew(dbus_conn)
	if mdns_err != nil {
		log.Fatalf("Could not setup mDNS.")
	}
	// Begin Avahi steps here:
	server.SetServerName("simplelibrary.local")

	// Connect via Avahi to LED controllers set in .env:
	// fmt.Println("Looking for LED controllers via mDNS...")

	// Connect to CouchDB database set in .env:
	fmt.Println("Connecting to CouchDB database...")
	client, _ := kivik.New("SimpleLibrary", couchdb_host)
	var kivik_err = client.Authenticate(context.TODO(), couchdb.BasicAuth(couchdb_user, couchdb_pass))
	if kivik_err != nil {
		log.Fatalf("Could not connect to CouchDB database, please check your .env credentials.")
	}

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
