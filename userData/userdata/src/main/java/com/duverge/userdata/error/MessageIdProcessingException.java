package com.duverge.userdata.error;

/** Raised when another request currently owns the Redis Message ID claim. */
public class MessageIdProcessingException extends RuntimeException {
    public MessageIdProcessingException(String message) {
        super(message);
    }
}
