package com.duverge.userdata.grpc;

import java.util.function.Supplier;

import org.springframework.grpc.server.service.GrpcService;

import com.duverge.userdata.error.DatabaseCapacityUnavailableException;
import com.duverge.userdata.service.PrivateChatService;
import com.example.userdata.grpc.ChatHistory;
import com.example.userdata.grpc.ChatPage;
import com.example.userdata.grpc.ChatRead;
import com.example.userdata.grpc.ChatReceipt;
import com.example.userdata.grpc.ConversationList;
import com.example.userdata.grpc.ConversationPage;
import com.example.userdata.grpc.ConversationSummary;
import com.example.userdata.grpc.OlderPage;
import com.example.userdata.grpc.PrivateChatServiceGrpc;
import com.example.userdata.grpc.PrivatePost;

import io.grpc.Status;
import io.grpc.stub.StreamObserver;

@GrpcService
public class PrivateChatServer extends PrivateChatServiceGrpc.PrivateChatServiceImplBase {
    private final PrivateChatService chat;

    public PrivateChatServer(PrivateChatService chat) {
        this.chat = chat;
    }

    private static PrivatePost post(PrivateChatService.Message message) {
        return PrivatePost.newBuilder().setMessageId(message.messageId()).setSenderId(message.senderId())
                .setRecipientId(message.recipientId()).setType(message.type()).setContent(message.content())
                .setSentAtUnixMillis(message.sentAtUnixMillis()).setCursor(message.cursor()).setRead(message.read()).build();
    }

    @Override
    public void savePrivate(PrivatePost request, StreamObserver<PrivatePost> observer) {
        respond(observer, () -> post(chat.save(request.getMessageId(), request.getSenderId(),
                request.getRecipientId(), request.getType(), request.getContent(), request.getSentAtUnixMillis())));
    }

    @Override
    public void history(ChatPage request, StreamObserver<ChatHistory> observer) {
        respond(observer, () -> {
            var result = ChatHistory.newBuilder();
            for (var message : chat.history(request.getPlayerId(), request.getPeerId(), request.getAfter(), request.getLimit())) {
                result.addItems(post(message));
            }
            return result.build();
        });
    }

    @Override
    public void conversations(ConversationPage request, StreamObserver<ConversationList> observer) {
        respond(observer, () -> {
            var inbox = chat.conversations(request.getPlayerId(), request.getBefore(), request.getLimit());
            var result = ConversationList.newBuilder().setTotalUnreadCount(inbox.totalUnreadCount());
            for (var row : inbox.items()) {
                result.addItems(ConversationSummary.newBuilder().setPeerId(row.peerId())
                        .setLatest(post(row.latest())).setUnreadCount(row.unreadCount()));
            }
            return result.build();
        });
    }

    @Override
    public void older(OlderPage request, StreamObserver<ChatHistory> observer) {
        respond(observer, () -> {
            var result = ChatHistory.newBuilder();
            for (var message : chat.older(request.getPlayerId(), request.getPeerId(),
                    request.getBefore(), request.getLimit())) {
                result.addItems(post(message));
            }
            return result.build();
        });
    }

    @Override
    public void markRead(ChatRead request, StreamObserver<ChatReceipt> observer) {
        respond(observer, () -> ChatReceipt.newBuilder().setChanged(chat.markRead(request.getPlayerId(),
                request.getPeerId(), request.getThrough())).build());
    }

    private static <T> void respond(StreamObserver<T> observer, Supplier<T> action) {
        try {
            observer.onNext(action.get());
            observer.onCompleted();
        } catch (IllegalArgumentException e) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Invalid chat request").asRuntimeException());
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED.withDescription("Database busy").asRuntimeException());
        }
    }
}
