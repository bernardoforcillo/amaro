// Calls the Go server's Connect service using the Connect protocol's JSON
// form: a unary call is a POST with the message as JSON. A
// google.protobuf.StringValue encodes as a bare JSON string.
//
// With generated TypeScript (buf generate + protoc-gen-es) you would use
// @connectrpc/connect-web and @connectrpc/connect-query instead.
export async function greet(name: string): Promise<string> {
  const res = await fetch("/greet.v1.GreetService/Greet", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(name),
  });
  const body = await res.json();
  if (!res.ok) {
    throw new Error(body.message ?? `request failed: ${res.status}`);
  }
  return body as string;
}
