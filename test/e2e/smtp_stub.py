"""A mailbox for the end-to-end tests: accepts every mail on 127.0.0.1:<port>,
except for recipients that start with "refused"."""
import email, email.policy, socketserver, threading


class Mailbox:
    def __init__(self, port):
        self.mails = []  # (recipients, email.message.EmailMessage)
        box = self

        class Handler(socketserver.StreamRequestHandler):
            def say(self, line):
                self.wfile.write(line.encode() + b"\r\n")

            def handle(self):
                self.say("220 stub")
                to = []
                while line := self.rfile.readline().decode().strip():
                    verb = line.upper()
                    if verb.startswith("RCPT"):
                        if "<refused" in line:
                            self.say("550 no such user")
                            continue
                        to.append(line[line.index("<") + 1:line.index(">")])
                    elif verb == "DATA":
                        self.say("354 go")
                        raw = b""
                        while (part := self.rfile.readline()) != b".\r\n":
                            raw += part[1:] if part.startswith(b"..") else part
                        box.mails.append((to, email.message_from_bytes(raw, policy=email.policy.default)))
                    elif verb == "QUIT":
                        self.say("221 bye")
                        return
                    self.say("250 ok")

        socketserver.ThreadingTCPServer.allow_reuse_address = True
        self.server = socketserver.ThreadingTCPServer(("127.0.0.1", port), Handler)
        self.server.daemon_threads = True
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def to(self, address):
        """The texts of the mails one address got, with their subjects."""
        return [(m["subject"], m.get_content()) for to, m in list(self.mails) if address in to]
