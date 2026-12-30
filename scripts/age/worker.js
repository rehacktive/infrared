import {Encrypter, Decrypter} from "age-encryption";

// Each operation runs in a fresh worker. The console terminates the worker
// after the operation or when the admin session ends.
self.onmessage = async ({data: {action, file, password, recipients}}) => {
  try {
    const input = new Uint8Array(await file.arrayBuffer());
    let output;
    if (action === "decrypt") {
      const reader = new Decrypter();
      reader.addPassphrase(password);
      output = await reader.decrypt(input);
    } else {
      const writer = new Encrypter();
      if (action === "password") {
        writer.setPassphrase(password);
      } else {
        for (const key of recipients) writer.addRecipient(key);
      }
      output = await writer.encrypt(input);
    }
    self.postMessage(output, [output.buffer]);
  } catch {
    self.postMessage(null);
  }
};
