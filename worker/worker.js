// The front door of bear-bridge. It runs at Cloudflare, behind the login of
// Cloudflare Access, and passes requests on through the tunnel to the Mac.
//
// It decides nothing about who may come in: Access does before it, and
// bear-bridge on the Mac checks the signed login of every request again. But it
// refuses what did not come through Access at all.

const LOGIN = "Cf-Access-Jwt-Assertion";

export default {
  async fetch(request, env) {
    if (!request.headers.get(LOGIN)) {
      return answer(403, "This address needs a login.");
    }
    try {
      const url = new URL(request.url);
      // Where this goes is set in the VPC service. Only the path counts here.
      const inside = new Request("http://127.0.0.1" + url.pathname + url.search, request);
      const response = await env.MAC.fetch(inside, { redirect: "manual" });
      return hidden(new Response(response.body, response));
    } catch {
      // The reason can quote the request, so it goes nowhere.
      return answer(502, "The Mac does not answer. It may be asleep or offline.");
    }
  },
};

function answer(status, text) {
  return hidden(new Response(text + "\n", { status, headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store" } }));
}

// hidden keeps an answer out of search engines.
function hidden(response) {
  response.headers.set("X-Robots-Tag", "noindex, nofollow");
  return response;
}
