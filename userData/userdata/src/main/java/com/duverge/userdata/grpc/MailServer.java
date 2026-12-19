package com.duverge.userdata.grpc;

import java.util.function.Supplier;

import org.springframework.grpc.server.service.GrpcService;

import com.duverge.userdata.error.DatabaseCapacityUnavailableException;
import com.duverge.userdata.service.MailService;
import com.example.userdata.grpc.Inbox;
import com.example.userdata.grpc.Letter;
import com.example.userdata.grpc.MailChange;
import com.example.userdata.grpc.MailPage;
import com.example.userdata.grpc.MailReward;
import com.example.userdata.grpc.MailSelection;
import com.example.userdata.grpc.MailServiceGrpc;

import io.grpc.Status;
import io.grpc.stub.StreamObserver;

@GrpcService
public class MailServer extends MailServiceGrpc.MailServiceImplBase {
    private final MailService mail;

    public MailServer(MailService mail) {
        this.mail = mail;
    }

    @Override
    public void listMail(MailPage request, StreamObserver<Inbox> observer) {
        respond(observer, () -> {
            var inbox = Inbox.newBuilder().setPlayerId(request.getPlayerId());
            for (var item : mail.list(request.getPlayerId(), request.getUnreadOnly(), request.getOffset(), request.getLimit())) {
                inbox.addLetters(Letter.newBuilder().setMailId(item.mailId()).setTitle(item.title())
                        .setSender(item.sender()).setBody(item.body()).setSentAtUnix(item.sentAtUnix())
                        .setRead(item.read()).setClaimed(item.claimed()).setGold(item.gold()).setOre(item.ore()));
            }
            return inbox.build();
        });
    }

    @Override
    public void readMail(MailSelection request, StreamObserver<MailChange> observer) {
        respond(observer, () -> MailChange.newBuilder().setPlayerId(request.getPlayerId())
                .setChanged(mail.markRead(request.getPlayerId(), request.getMailIdsList(), request.getAll())).build());
    }

    @Override
    public void claimMail(MailSelection request, StreamObserver<MailReward> observer) {
        respond(observer, () -> {
            var result = mail.claim(request.getPlayerId(), request.getMailIdsList(), request.getAll());
            return MailReward.newBuilder().setPlayerId(request.getPlayerId()).addAllMailIds(result.mailIds())
                    .setGold(result.gold()).setOre(result.ore()).setBalanceGold(result.balanceGold())
                    .setBalanceOre(result.balanceOre()).build();
        });
    }

    @Override
    public void deleteRead(MailSelection request, StreamObserver<MailChange> observer) {
        respond(observer, () -> MailChange.newBuilder().setPlayerId(request.getPlayerId())
                .setChanged(mail.deleteRead(request.getPlayerId(), request.getMailIdsList(), request.getAll())).build());
    }

    private static <T> void respond(StreamObserver<T> observer, Supplier<T> action) {
        try {
            observer.onNext(action.get());
            observer.onCompleted();
        } catch (IllegalArgumentException e) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Invalid mail request").asRuntimeException());
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED.withDescription("Database busy").asRuntimeException());
        }
    }
}
