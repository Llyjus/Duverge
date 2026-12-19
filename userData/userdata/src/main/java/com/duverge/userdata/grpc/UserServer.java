package com.duverge.userdata.grpc;

import org.springframework.grpc.server.service.GrpcService;

import com.duverge.userdata.error.DatabaseCapacityUnavailableException;
import com.duverge.userdata.error.DuplicateMessageIdException;
import com.duverge.userdata.error.MessageIdProcessingException;
import com.duverge.userdata.error.MessageIdStateException;
import com.duverge.userdata.error.PasswordHashUnavailableException;
import com.duverge.userdata.service.MatchHistoryService;
import com.duverge.userdata.service.MatchResultService;
import com.duverge.userdata.service.PlayerProgressService;
import com.duverge.userdata.service.ProgressRules;
import com.duverge.userdata.service.UserService;
import com.example.userdata.grpc.MatchResultRequest;
import com.example.userdata.grpc.MatchResultResponse;
import com.example.userdata.grpc.PlayerIdRequest;
import com.example.userdata.grpc.PlayerIdResponse;
import com.example.userdata.grpc.PlayerProgressRequest;
import com.example.userdata.grpc.PlayerProgressResponse;
import com.example.userdata.grpc.PublicStanding;
import com.example.userdata.grpc.RecentMatch;
import com.example.userdata.grpc.RecentMatchesRequest;
import com.example.userdata.grpc.RecentMatchesResponse;
import com.example.userdata.grpc.UserDataServiceGrpc;
import com.example.userdata.grpc.UserLoginRequest;
import com.example.userdata.grpc.UserLoginResponse;
import com.example.userdata.grpc.UserRegistrationRequest;
import com.example.userdata.grpc.UserRegistrationResponse;

import io.grpc.Status;
import io.grpc.stub.StreamObserver;
import io.micrometer.core.instrument.MeterRegistry;
import io.micrometer.core.instrument.Timer;

@GrpcService
public class UserServer extends UserDataServiceGrpc.UserDataServiceImplBase {
    private final UserService userService;
    private final MeterRegistry meterRegistry;

    private final PlayerProgressService progressService;

    private final MatchResultService matchResults;
    private final ProgressRules progressRules;
    private final MatchHistoryService history;

    public UserServer(UserService userService, MeterRegistry meterRegistry, PlayerProgressService progressService,
            MatchResultService matchResults, ProgressRules progressRules, MatchHistoryService history) {
        this.history = history;
        this.progressRules = progressRules;
        this.matchResults = matchResults;
        this.progressService = progressService;
        this.userService = userService;
        this.meterRegistry = meterRegistry;
    }

    @Override
    public void recentMatches(RecentMatchesRequest request, StreamObserver<RecentMatchesResponse> observer) {
        if (!request.getPlayerId().matches("[1-9][0-9]{11}") || request.getOffset() < 0
                || request.getOffset() > 1000000 || request.getLimit() < 1 || request.getLimit() > 20) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Invalid history query").asRuntimeException());
            return;
        }
        try {
            var response = RecentMatchesResponse.newBuilder().setPlayerId(request.getPlayerId());
            var rows = recordLatency("recentMatches", () -> history.recent(
                    request.getPlayerId(), request.getOffset(), request.getLimit()));
            for (var row : rows) {
                var match = RecentMatch.newBuilder().setRoomType(row.roomType()).setGameMode(row.gameMode())
                        .setEndedAtUnix(row.endedAtUnix()).setRank(row.rank()).setTeamId(row.teamId())
                        .setWinnerTeamId(row.winnerTeamId());
                for (var player : row.players()) {
                    match.addPlayers(PublicStanding.newBuilder().setPlayerId(player.playerId())
                            .setTeamId(player.teamId()).setRank(player.rank()));
                }
                response.addMatches(match);
            }
            observer.onNext(response.build());
            observer.onCompleted();
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED.withDescription("Database busy").asRuntimeException());
        }
    }

    @Override
    public void recordMatchResult(MatchResultRequest request, StreamObserver<MatchResultResponse> observer) {
        try {
            recordLatency("recordMatchResult", () -> {
                var players = request.getPlayersList().stream()
                        .map(p -> new MatchResultService.Participant(p.getAccountId(), p.getTeamId(), p.getRank()))
                        .toList();
                matchResults.record(request.getCompletionId(), request.getInstanceId(), request.getRoomId(),
                        request.getRoomType(), request.getGameMode(), request.getCompletedAtUnixMillis(),
                        request.getWinnerTeamId(), request.getSettlementJson(), players);
                return true;
            });
        } catch (IllegalArgumentException e) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Invalid match result").asRuntimeException());
            return;
        } catch (MatchResultService.ConflictException e) {
            observer.onError(Status.ALREADY_EXISTS.withDescription("Conflicting match result").asRuntimeException());
            return;
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED.withDescription("Database busy").asRuntimeException());
            return;
        }
        observer.onNext(MatchResultResponse.newBuilder().setCompletionId(request.getCompletionId()).build());
        observer.onCompleted();
    }

    @Override
    public void getPlayerProgress(PlayerProgressRequest request, StreamObserver<PlayerProgressResponse> observer) {
        if (!request.getPlayerId().matches("[1-9][0-9]{11}")) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Invalid player ID").asRuntimeException());
            return;
        }
        try {
            var progress = recordLatency("getPlayerProgress",
                    () -> progressService.findByPlayerId(request.getPlayerId()));
            if (progress.isEmpty()) {
                observer.onError(Status.NOT_FOUND.withDescription("Player not found").asRuntimeException());
                return;
            }
            var row = progress.get();
            var response = PlayerProgressResponse.newBuilder()
                    .setPlayerId(request.getPlayerId())
                    .setLevel(row.getLevel())
                    .setExperience(row.getExperience())
                    .setRankedPoints(row.getRankedPoints())
                    .setRankedPosition(history.rankedPosition(request.getPlayerId()))
                    .setSoloLeaguePoints(row.getSoloLeaguePoints())
                    .setDuoLeaguePoints(row.getDuoLeaguePoints());
            progressRules.nextLevel(row.getLevel()).ifPresent(response::setExperienceToNextLevel);
            observer.onNext(response.build());
            observer.onCompleted();
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED
                    .withDescription("Database capacity is temporarily exhausted").asRuntimeException());
        }
    }

    @Override
    public void resolvePlayerId(PlayerIdRequest request, StreamObserver<PlayerIdResponse> observer) {
        boolean byAccount = request.hasAccountId();
        if (byAccount ? request.getAccountId().isBlank() || request.getAccountId().length() > 128
                : !request.getPlayerId().matches("[1-9][0-9]{11}")) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Invalid player lookup").asRuntimeException());
            return;
        }

        java.util.Optional<String> resolved;
        try {
            resolved = recordLatency("resolvePlayerId", () -> byAccount
                    ? userService.resolvePlayerId(request.getAccountId())
                    : userService.resolveAccountId(request.getPlayerId()));
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED
                    .withDescription("Database capacity is temporarily exhausted").asRuntimeException());
            return;
        }
        if (resolved.isEmpty()) {
            observer.onError(Status.NOT_FOUND.withDescription("Player not found").asRuntimeException());
            return;
        }
        observer.onNext(PlayerIdResponse.newBuilder()
                .setAccountId(byAccount ? request.getAccountId() : resolved.get())
                .setPlayerId(byAccount ? resolved.get() : request.getPlayerId())
                .build());
        observer.onCompleted();
    }

    @Override
    public void userLogin(
            UserLoginRequest request,
            StreamObserver<UserLoginResponse> responseObserver) {

        UserService.LoginOutcome loginOutcome;
        try {
            loginOutcome = recordLatency("userLogin", () -> userService.checkUserWithResponse(
                    request.getMessageId(), request.getAccountId(), request.getPassword()));
        } catch (PasswordHashUnavailableException e) {
            responseObserver.onError(Status.RESOURCE_EXHAUSTED
                    .withDescription("Password hashing capacity is temporarily exhausted")
                    .asRuntimeException());
            return;
        } catch (DatabaseCapacityUnavailableException e) {
            responseObserver.onError(Status.RESOURCE_EXHAUSTED
                    .withDescription("Database capacity is temporarily exhausted")
                    .asRuntimeException());
            return;
        } catch (DuplicateMessageIdException e) {
            responseObserver.onError(Status.ALREADY_EXISTS
                    .withDescription("Message ID has already been processed")
                    .asRuntimeException());
            return;
        } catch (MessageIdProcessingException e) {
            responseObserver.onError(Status.ABORTED
                    .withDescription(e.getMessage())
                    .asRuntimeException());
            return;
        } catch (MessageIdStateException e) {
            responseObserver.onError(Status.FAILED_PRECONDITION
                    .withDescription(e.getMessage())
                    .asRuntimeException());
            return;
        }
        
        UserLoginResponse response = UserLoginResponse.newBuilder()
                .setMessageId(request.getMessageId())
                .setResult(loginOutcome.result())
                .setSessionId(loginOutcome.sessionId())
                .build();

        responseObserver.onNext(response);
        responseObserver.onCompleted();
    }

    @Override
    public void userRegistration(
            UserRegistrationRequest request,
            StreamObserver<UserRegistrationResponse> responseObserver) {

        boolean userSetResult;
        try {
            userSetResult = recordLatency("userRegistration", () -> userService.setNewUser(
                    request.getMessageId(), request.getAccountId(), request.getPassword()));
        } catch (PasswordHashUnavailableException e) {
            responseObserver.onError(Status.RESOURCE_EXHAUSTED
                    .withDescription("Password hashing capacity is temporarily exhausted")
                    .asRuntimeException());
            return;
        } catch (DatabaseCapacityUnavailableException e) {
            responseObserver.onError(Status.RESOURCE_EXHAUSTED
                    .withDescription("Database capacity is temporarily exhausted")
                    .asRuntimeException());
            return;
        } catch (DuplicateMessageIdException e) {
            responseObserver.onError(Status.ALREADY_EXISTS
                    .withDescription("Message ID has already been processed")
                    .asRuntimeException());
            return;
        } catch (MessageIdProcessingException e) {
            responseObserver.onError(Status.ABORTED
                    .withDescription(e.getMessage())
                    .asRuntimeException());
            return;
        } catch (MessageIdStateException e) {
            responseObserver.onError(Status.FAILED_PRECONDITION
                    .withDescription(e.getMessage())
                    .asRuntimeException());
            return;
        }

        UserRegistrationResponse response = UserRegistrationResponse.newBuilder()
                .setMessageId(request.getMessageId())
                .setResult(userSetResult)
                .build();

        responseObserver.onNext(response);
        responseObserver.onCompleted();
    }

    private <T> T recordLatency(String method, java.util.function.Supplier<T> operation) {
        Timer timer = Timer.builder("userdata.grpc.server.requests")
                .description("UserData gRPC request duration")
                .tag("method", method)
                .register(meterRegistry);
        return timer.record(operation);
    }
}
