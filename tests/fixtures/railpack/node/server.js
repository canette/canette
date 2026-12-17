const http = require("node:http")

http
  .createServer((_req, res) => {
    res.writeHead(200, { "content-type": "text/plain" })
    res.end("canette-hardened-node\n")
  })
  .listen(Number(process.env.PORT) || 3000)
