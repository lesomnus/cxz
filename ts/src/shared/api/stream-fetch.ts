import { RPCStreamError } from "#src/shared/logs/rpc-diagnostics.ts";
import { gatewayFetch, noteRefusal } from "./refusals.ts";

// WebKit can queue POSTs behind six subscriptions even when navigation
// reports h2. Two nodes each keep two Watches and one Listen open. Use the
// existing socket transport for those subscriptions, keeping finite transfers
// on fetch. The user agent also says AppleWebKit in Chromium.
function usesSocket(url: URL) {
  return (
    url.protocol === "http:" ||
    (url.protocol === "https:" &&
      globalThis.navigator?.vendor === "Apple Computer, Inc." &&
      /\/(Watch|Listen)$/.test(url.pathname))
  );
}

export const rpcFetch: typeof fetch = (input, init) => {
  const url = new URL(input instanceof Request ? input.url : String(input));
  const headers = new Headers(init?.headers);
  if (
    !usesSocket(url) ||
    !/^application\/connect\+(json|proto)$/.test(
      headers.get("Content-Type") ?? "",
    )
  )
    return gatewayFetch(input, { ...init, credentials: "same-origin" });
  const asked = url.href;
  return streamFetch(url, init ?? {}, headers).then((response) => {
    noteRefusal(asked, response);
    return response;
  });
};

async function streamFetch(url: URL, init: RequestInit, headers: Headers) {
  const body = await new Response(init.body).arrayBuffer();
  init.signal?.throwIfAborted();
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  url.pathname = url.pathname.replace(/^(\/c\/[^/]+)?\//, "$1/rpc-stream/");
  const socket = new WebSocket(url);
  socket.binaryType = "arraybuffer";
  return new Promise<Response>((resolve, reject) => {
    let controller: ReadableStreamDefaultController<Uint8Array>;
    let receivedHead = false,
      ended = false;
    const cleanup = () => {
      init.signal?.removeEventListener("abort", aborted);
      socket.close();
    };
    const fail = (error: unknown) => {
      if (ended) return;
      ended = true;
      reject(error);
      controller.error(error);
      cleanup();
    };
    const aborted = () =>
      fail(init.signal?.reason ?? new DOMException("Aborted", "AbortError"));
    const stream = new ReadableStream<Uint8Array>(
      {
        start(value) {
          controller = value;
        },
        cancel() {
          ended = true;
          cleanup();
        },
      },
      new ByteLengthQueuingStrategy({ highWaterMark: 8 << 20 }),
    );
    socket.onopen = () => {
      socket.send(
        JSON.stringify({ headers: Object.fromEntries(headers.entries()) }),
      );
      socket.send(body);
    };
    socket.onmessage = (event) => {
      if (ended) return;
      try {
        if (typeof event.data === "string") {
          const frame = JSON.parse(event.data);
          if (frame.error) throw new TypeError(frame.error);
          if (frame.done && receivedHead) {
            ended = true;
            controller.close();
            cleanup();
          } else if (
            !receivedHead &&
            Number.isInteger(frame.status) &&
            frame.status >= 200 &&
            frame.status <= 599
          ) {
            receivedHead = true;
            resolve(
              new Response(stream, {
                status: frame.status,
                headers: frame.headers,
              }),
            );
          } else throw new TypeError("Invalid RPC stream response");
        } else {
          if (!receivedHead) throw new TypeError("Missing RPC stream headers");
          if (event.data.byteLength > (controller.desiredSize ?? 0))
            throw new TypeError("RPC stream consumer is too slow");
          controller.enqueue(new Uint8Array(event.data));
        }
      } catch (error) {
        fail(error);
      }
    };
    let connectionFailed = false;
    socket.onerror = () => {
      connectionFailed = true;
    };
    socket.onclose = (event) =>
      fail(
        new RPCStreamError(
          connectionFailed
            ? "RPC stream connection failed"
            : "RPC stream disconnected",
          event?.code ?? 1006,
          event?.reason ?? "",
          event?.wasClean ?? false,
        ),
      );
    init.signal?.addEventListener("abort", aborted, { once: true });
    if (init.signal?.aborted) aborted();
  });
}
