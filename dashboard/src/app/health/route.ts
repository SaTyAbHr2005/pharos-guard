/** Says that this program runs. It says nothing about the API. */
export function GET(): Response {
  return Response.json({ status: "ok" });
}
