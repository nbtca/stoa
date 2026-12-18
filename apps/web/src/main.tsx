// The stylesheets come first: layers.css fixes the cascade order before any component
// stylesheet declares its layer.
import "./styles/layers.css";
import "./styles/tokens.css";
import "./styles/base.css";
import "./styles/features.css";
import { render } from "preact";
import { Confirmation } from "./app/confirmation.tsx";
import { Home } from "./lobby/home.tsx";
import { RoomLobby } from "./lobby/room.tsx";
import { Meeting } from "./meeting/meeting.tsx";
import { session } from "./stores/meeting.ts";
import { load, roomFromPath } from "./stores/room.ts";

function Page() {
  const current = session.value;
  if (current) {
    return <Meeting current={current} />;
  }
  return roomFromPath() ? <RoomLobby /> : <Home />;
}

function App() {
  return (
    <>
      <Page />
      <Confirmation />
    </>
  );
}

const root = document.getElementById("app");
if (root) {
  render(<App />, root);
  await load();
}
