# framer

A bounded batch decoder for a data frame followed by a heartbeat. Each frame
starts with a four-byte big-endian payload length and a one-byte kind. The
first byte of a data payload is its priority (0, 1 or 2), which maps to a
weight of 1, 2 or 4. A heartbeat has an empty payload. The data kind is 1,
and the heartbeat kind is 2 on macOS and 3 on other targets.

`receive` copies an assembled batch into a 16 KiB buffer. `validate_received`
takes that buffer by value, checks the data length against a caller-supplied
limit and returns the buffer with the validation outcome. The two frames
share the receive storage through views.

Shows how to:

- split an array of frame views with `split_write`, give a worker read access
  to a whole half and assign the second frame through the sibling half;
- pass a payload enum to each scoped worker, then join and handle its nested
  `Result` for framing and payload errors;
- use a target-selected `View<Text>` name with a constant table whose length
  depends on `checked_enum` of an enum declared later;
- check a wire priority against a temporary array with `checked_slice`.

The [source](src/frame.pert) tests a full receive buffer, ownership on
rejection, malformed frames, payload errors and the target's kind table.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/framer "$work/framer"
cd "$work/framer"
pert plan --write-lock
pert check
pert build
pert test --config debug
pert test --config release
```
