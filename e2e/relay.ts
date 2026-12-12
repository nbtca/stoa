import { createConnection, createServer, type Socket } from "node:net";

export type Relay = {
  /**
   * Drops every client connection but leaves the server side open and silent, as a
   * network change does: the server sees no close until its pings go unanswered.
   */
  cut(): void;
  /** How many connections the relay has accepted so far. */
  connections(): number;
  close(): void;
};

/** Forwards TCP connections on listen ("host:port") to target. */
export async function startRelay(listen: string, target: string): Promise<Relay> {
  const [targetHost = "", targetPort = ""] = target.split(":");
  const [host = "", port = ""] = listen.split(":");
  const clients = new Set<Socket>();
  const upstreams = new Set<Socket>();
  let accepted = 0;
  const server = createServer((client) => {
    accepted++;
    const upstream = createConnection({ host: targetHost, port: Number(targetPort) });
    clients.add(client);
    upstreams.add(upstream);
    client.pipe(upstream);
    upstream.pipe(client);
    client.on("error", () => {});
    upstream.on("error", () => client.destroy());
    client.on("close", () => clients.delete(client));
    upstream.on("close", () => {
      upstreams.delete(upstream);
      client.destroy();
    });
  });
  await new Promise<void>((resolve) => server.listen(Number(port), host, resolve));
  return {
    cut: () => {
      for (const upstream of upstreams) {
        upstream.unpipe();
        upstream.removeAllListeners("close");
        upstream.pause();
      }
      for (const client of clients) {
        client.unpipe();
        client.destroy();
      }
    },
    connections: () => accepted,
    close: () => {
      server.close();
      for (const socket of [...clients, ...upstreams]) {
        socket.destroy();
      }
    },
  };
}
