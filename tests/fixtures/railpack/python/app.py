from flask import Flask

app = Flask(__name__)


@app.get("/")
def index():
    return "canette-hardened-python\n", 200, {"Content-Type": "text/plain"}
